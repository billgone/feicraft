package feishumock

// 回放（迭代 021 M4）：按 cassette（capture.fcap）严格匹配。miss 显式失败
// 并记 journal，禁止静默直通真实飞书。同一匹配键的多条记录按录制顺序消费
// （对应重复调用）；WS 按 events.jsonl 中出站帧顺序回放。

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// replayIndex 是从 events.jsonl 加载的回放索引。
type replayIndex struct {
	mu        sync.Mutex
	dir       string
	httpByKey map[string][]*HTTPEvent
	wsOut     []*WSEvent
	wsCursor  int
	count     int64
}

func loadReplayIndex(dir string) (*replayIndex, error) {
	events, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil, fmt.Errorf("feishumock: 打开回放 cassette 失败: %w", err)
	}
	defer events.Close()
	index := &replayIndex{dir: dir, httpByKey: map[string][]*HTTPEvent{}}
	scanner := bufio.NewScanner(events)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var line struct {
			Kind string     `json:"kind"`
			HTTP *HTTPEvent `json:"http"`
			WS   *WSEvent   `json:"ws"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			return nil, fmt.Errorf("feishumock: cassette 事件损坏: %w", err)
		}
		index.count++
		switch line.Kind {
		case "http":
			if line.HTTP != nil && line.HTTP.MatchKey != "" {
				index.httpByKey[line.HTTP.MatchKey] = append(index.httpByKey[line.HTTP.MatchKey], line.HTTP)
			}
		case "ws":
			if line.WS != nil && line.WS.Dir == "out" {
				index.wsOut = append(index.wsOut, line.WS)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("feishumock: cassette 读取失败: %w", err)
	}
	return index, nil
}

// matchHTTP 取出该匹配键的下一条记录（顺序消费）；miss 显式报错。
func (i *replayIndex) matchHTTP(key string) (*HTTPEvent, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	list := i.httpByKey[key]
	if len(list) == 0 {
		return nil, fmt.Errorf("feishumock: 回放未命中 match_key=%s（cassette 缺少该请求）", key)
	}
	event := list[0]
	i.httpByKey[key] = list[1:]
	return event, nil
}

// readBlob 读 cassette 正文。
func (i *replayIndex) readBlob(ref string) ([]byte, error) {
	if ref == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(i.dir, filepath.FromSlash(ref)))
	if err != nil {
		return nil, fmt.Errorf("feishumock: 读 cassette blob 失败: %w", err)
	}
	return data, nil
}

// nextWSFrame 顺序取下一条出站帧；耗尽返回 nil。
func (i *replayIndex) nextWSFrame() (*WSEvent, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.wsCursor >= len(i.wsOut) {
		return nil, nil
	}
	event := i.wsOut[i.wsCursor]
	i.wsCursor++
	return event, nil
}
