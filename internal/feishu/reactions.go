package feishu

import (
	"context"
	"errors"
	"strings"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbreactions "github.com/billgone/feicraft/internal/pb/reactions"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// PutReaction 新增 OK 回应并返回服务端确认数量。
func (c *Client) PutReaction(ctx context.Context, messageID string) (int32, error) {
	return c.PutReactionType(ctx, messageID, "OK")
}

// DeleteReaction 撤销 OK 回应并返回服务端确认数量。
func (c *Client) DeleteReaction(ctx context.Context, messageID string) (int32, error) {
	return c.DeleteReactionType(ctx, messageID, "OK")
}

// PutReactionType 新增任意表情键回应并返回服务端确认数量；reactionType 为
// 官方 EMOTION 键（如 OK/THUMBSUP），去空白后不得为空。
func (c *Client) PutReactionType(ctx context.Context, messageID, reactionType string) (int32, error) {
	return c.putDeleteReactionType(ctx, proto.CommandPutReaction, messageID, reactionType)
}

// DeleteReactionType 撤销任意表情键回应并返回服务端确认数量。
func (c *Client) DeleteReactionType(ctx context.Context, messageID, reactionType string) (int32, error) {
	return c.putDeleteReactionType(ctx, proto.CommandDeleteReaction, messageID, reactionType)
}

func (c *Client) putDeleteReactionType(ctx context.Context, command int32, messageID, reactionType string) (int32, error) {
	messageID = strings.TrimSpace(messageID)
	reactionType = strings.TrimSpace(reactionType)
	if messageID == "" {
		return 0, errors.New("message ID is required")
	}
	if reactionType == "" {
		return 0, errors.New("reaction type is required")
	}
	fields := &pbreactions.DeleteReactionRequest{MessageId: goproto.String(messageID), ReactionType: goproto.String(reactionType)}
	if command == proto.CommandPutReaction {
		response := &pbreactions.PutReactionResponse{}
		_, err := c.gatewayProto(ctx, command, &pbreactions.PutReactionRequest{
			MessageId: fields.MessageId, ReactionType: fields.ReactionType,
		}, response)
		return response.GetCount(), err
	}
	response := &pbreactions.DeleteReactionResponse{}
	_, err := c.gatewayProto(ctx, command, fields, response)
	return response.GetCount(), err
}

// PullReactions 拉取消息已有回应和本人状态；请求始终解析用户与成员。
func (c *Client) PullReactions(ctx context.Context, messageID string) (model.ReactionBatch, error) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return model.ReactionBatch{}, errors.New("message ID is required")
	}
	response := &pbreactions.PullReactionsResponse{}
	_, err := c.gatewayProto(ctx, proto.CommandPullReactions, &pbreactions.PullReactionsRequest{
		MessageIds: []string{messageID}, FetchUsers: goproto.Bool(true), FetchChatters: goproto.Bool(true),
	}, response)
	if err != nil {
		return model.ReactionBatch{}, err
	}
	batch := model.ReactionBatch{MessageReactions: make([]model.MessageReaction, 0, len(response.GetMessageReactions())),
		SelfReactionStatus: make([]model.ReactionStatus, 0, len(response.GetSelfReactionStatus()))}
	for _, message := range response.GetMessageReactions() {
		projected := messageReactionProjection(message)
		if projected.MessageID == "" {
			projected.MessageID = messageID
		}
		batch.MessageReactions = append(batch.MessageReactions, projected)
	}
	for _, status := range response.GetSelfReactionStatus() {
		statusMessageID := status.GetMessageId()
		if statusMessageID == "" {
			statusMessageID = messageID
		}
		batch.SelfReactionStatus = append(batch.SelfReactionStatus, model.ReactionStatus{
			UserID: status.GetUserId(), MessageID: statusMessageID, ReactionType: status.GetReactionType(),
			IsCancelled: status.GetIsCancelled(), NanoUpdateTime: status.GetNanoUpdateTime(),
		})
	}
	return batch, nil
}

func messageReactionProjection(message *pbentities.MessageReaction) model.MessageReaction {
	projected := model.MessageReaction{MessageID: message.GetMessageId(), UpdateTime: message.GetUpdateTime(), NanoUpdateTime: message.GetNanoUpdateTime()}
	for _, reaction := range message.GetReactions() {
		projected.Reactions = append(projected.Reactions, model.Reaction{
			Type: reaction.GetType(), Count: reaction.GetCount(),
			UserIDs: append([]string(nil), reaction.GetUserIds()...), ChatterIDs: append([]string(nil), reaction.GetChatterIds()...),
			UpdateTimes: copyReactionTimes(reaction.GetUdpateTimes()), NanoUpdateTimes: copyReactionTimes(reaction.GetNanoUpdateTimes()),
			NanoUpdateTime: reaction.GetNanoUpdateTime(),
		})
	}
	return projected
}

func copyReactionTimes(input map[string]int64) map[string]int64 {
	if input == nil {
		return nil
	}
	output := make(map[string]int64, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}
