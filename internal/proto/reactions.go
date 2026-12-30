package proto

import (
	"fmt"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbreactions "github.com/billgone/feicraft/internal/pb/reactions"
	goproto "google.golang.org/protobuf/proto"
)

const (
	CommandPullReactions  = 24
	CommandPutReaction    = 25
	CommandDeleteReaction = 26
	CommandPushReactions  = 27
)

// ParsePushReactions 解 cmd 27 回应事件；空载荷返回空切片，坏载荷显式报错。
func ParsePushReactions(payload []byte) ([]model.ReactionEvent, error) {
	var push pbreactions.PushReactions
	if err := goproto.Unmarshal(payload, &push); err != nil {
		return nil, fmt.Errorf("%w: %v", errWire, err)
	}
	events := make([]model.ReactionEvent, 0, len(push.GetMessageReactions()))
	for _, message := range push.GetMessageReactions() {
		events = append(events, reactionEvent(message))
	}
	return events, nil
}

func reactionEvent(message *pbentities.MessageReaction) model.ReactionEvent {
	var reactions []model.Reaction
	for _, reaction := range message.GetReactions() {
		reactions = append(reactions, model.Reaction{
			Type: reaction.GetType(), Count: reaction.GetCount(),
			UserIDs: append([]string(nil), reaction.GetUserIds()...), ChatterIDs: append([]string(nil), reaction.GetChatterIds()...),
			UpdateTimes: copyInt64Map(reaction.GetUdpateTimes()), NanoUpdateTimes: copyInt64Map(reaction.GetNanoUpdateTimes()),
			NanoUpdateTime: reaction.GetNanoUpdateTime(),
		})
	}
	return model.ReactionEvent{MessageID: message.GetMessageId(), Reactions: reactions,
		UpdateTime: message.GetUpdateTime(), NanoUpdateTime: message.GetNanoUpdateTime()}
}

func copyInt64Map(input map[string]int64) map[string]int64 {
	if input == nil {
		return nil
	}
	output := make(map[string]int64, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}
