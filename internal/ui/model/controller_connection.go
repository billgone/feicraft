package model

import (
	"context"
	"errors"
	"time"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

func (c *Controller) connectionCurrentLocked(client Client, accountID string, generation uint64) bool {
	return c.client == client && c.accountID == accountID && c.generation == generation
}

func (c *Controller) stopCatchupLocked() {
	if c.catchupCancel != nil {
		c.catchupCancel()
		c.catchupCancel = nil
	}
	c.catchupClient = nil
}

// ConnectionReady 由协议 OnConnected 钩子调用；每次 Connected 转换取消上一轮
// 并启动独立补收。方法不执行网络请求，也不阻塞实时读循环。
func (c *Controller) ConnectionReady(client Client) {
	if client == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.client != client || client.State() != coremodel.Connected {
		return
	}
	if c.catchupClient == client && c.catchupCancel != nil {
		return
	}
	c.stopCatchupLocked()
	parent := c.runCtx
	if parent == nil {
		parent = c.ctx
	}
	ctx, cancel := context.WithCancel(parent)
	c.catchupCancel = cancel
	c.catchupClient = client
	accountID, generation, downAt := c.accountID, c.generation, c.downAt
	c.catchupWG.Add(1)
	go c.coordinateCatchup(ctx, client, accountID, generation, downAt)
	// 标记列表（cmd 2484）与会话数据独立，连接就绪即并行拉取。
	c.catchupWG.Add(1)
	go c.refreshFlags(ctx, client, accountID, generation)
	// 链接预览（cmd 1310）：恢复态活动会话不经 SelectChat，连接就绪后对
	// 活动会话触发一次（真机 2026-12-28 实证连接就绪触发缺失；其余会话
	// 在 SelectChat 按需拉取，避免并发限流）。
	if chatIDs := c.chatIDsNeedingURLPreviewLocked(); len(chatIDs) > 0 {
		c.catchupWG.Add(1)
		chatIDs := chatIDs
		go func() {
			defer c.catchupWG.Done()
			c.scheduleURLPreviewRefresh(client, accountID, generation, chatIDs)
		}()
	}
}

// Connect creates a fresh protocol client because Disconnect is terminal for a
// feishu.Client. Run remains active until disconnect, sign-out, or application exit.
func (c *Controller) Connect(ctx context.Context) error {
	c.mu.Lock()
	if !c.state.SignedIn || c.client == nil {
		c.mu.Unlock()
		return errors.New("sign in first")
	}
	if c.state.Connection == coremodel.Connected || c.state.Connection == coremodel.Connecting {
		c.mu.Unlock()
		return nil
	}
	session := c.session
	generation := c.generation
	c.mu.Unlock()
	client, err := c.newClient(session)
	if err != nil {
		c.logger.Error("重连时创建飞书客户端失败", "error", logging.RedactText(err.Error()))
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return err
	}
	c.mu.Lock()
	if c.closed || c.generation != generation {
		c.mu.Unlock()
		_ = client.Disconnect()
		return context.Canceled
	}
	if c.client != nil && c.client != client {
		_ = c.client.Disconnect()
	}
	if c.runCancel != nil {
		c.runCancel()
	}
	runCtx, cancel := context.WithCancel(c.ctx)
	c.runCancel = cancel
	c.runCtx = runCtx
	if c.downAt.IsZero() {
		c.downAt = time.Now().UTC()
	}
	c.client = client
	c.state.Busy = true
	c.state.Status = "Connecting to Feishu…"
	c.state.Connection = coremodel.Connecting
	c.connecting = true
	c.mu.Unlock()
	c.changed()
	c.mu.Lock()
	if c.client == client {
		c.startConsumeLocked(client)
	}
	c.mu.Unlock()
	go c.monitor(runCtx, client)

	go func() {
		err := client.Run(runCtx)
		cancel()
		if runCtx.Err() != nil {
			return
		}
		c.mu.Lock()
		current := c.client == client
		if current {
			c.connecting = false
			c.state.Busy = false
			c.state.Connection = coremodel.Disconnected
			c.state.Status = "Disconnected. You can reconnect."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		if err != nil {
			c.logger.Warn("飞书连接循环结束", "error", logging.RedactText(err.Error()))
		}
	}()
	return nil
}

// monitor reflects protocol connection transitions even when no message arrives.
func (c *Controller) monitor(ctx context.Context, client Client) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state := client.State()
			c.mu.Lock()
			current := c.client == client
			changed := current && (c.state.Connection != state || (state == coremodel.Connected && c.connecting))
			ready := false
			if changed {
				c.state.Connection = state
				if state == coremodel.Connected {
					c.connecting = false
					c.state.Busy = false
					c.state.Status = "Connected."
					ready = true
				} else {
					c.stopCatchupLocked()
					if c.downAt.IsZero() {
						c.downAt = time.Now().UTC()
					}
				}
			}
			c.mu.Unlock()
			if changed {
				c.changed()
			}
			if ready {
				c.ConnectionReady(client)
			}
		}
	}
}

// Disconnect closes the active websocket and records the terminal UI state.
func (c *Controller) Disconnect() error {
	c.mu.Lock()
	client := c.client
	cancel := c.runCancel
	c.runCancel = nil
	c.runCtx = nil
	c.stopCatchupLocked()
	c.downAt = time.Now().UTC()
	c.connecting = false
	c.state.Busy = false
	c.state.Connection = coremodel.Disconnected
	c.state.Status = "Disconnected."
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	var err error
	if client != nil {
		err = client.Disconnect()
	}
	c.changed()
	return err
}

// Close releases background work. It is safe to call more than once.
func (c *Controller) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	client := c.client
	cancel := c.runCancel
	c.runCancel = nil
	c.runCtx = nil
	c.stopCatchupLocked()
	c.mu.Unlock()
	c.cancel()
	if cancel != nil {
		cancel()
	}
	if client != nil {
		return client.Disconnect()
	}
	return nil
}
