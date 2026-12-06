package main

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/gotd/contrib/storage"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

type Bot struct {
	telegram *telegram.Client
	peers    storage.PeerStorage
}

func NewBot(client *telegram.Client, peers storage.PeerStorage) Bot {
	return Bot{client, peers}
}

func (bot Bot) channelMessageHandler(_ context.Context) tg.NewChannelMessageHandler {
	alarmWords := []string{"кек", "лол", "щет"}

	return func(ctx context.Context, e tg.Entities, u *tg.UpdateNewChannelMessage) error {
		msg, ok := u.Message.(*tg.Message)
		if ok {
			if msg.Out {
				return nil
			}

			channel, ok := msg.PeerID.(*tg.PeerChannel)
			if !ok {
				logger.Info("Not a *tg.PeerChannel")
				return nil
			}

			// Filter
			stop := true
			for i := range alarmWords {
				if strings.Contains(msg.Message, alarmWords[i]) {
					stop = false
					break
				}
			}

			if stop {
				return nil
			}

			if err := bot.sendEmojiReaction(ctx, &tg.InputPeerChannel{ChannelID: channel.ChannelID}, msg.ID, "❤️"); err != nil {
				logger.Info("Telegram API error", zap.Error(err))
				return err
			}
		}

		return nil
	}
}

func (bot Bot) privateMessageHandler(ctx context.Context) tg.NewMessageHandler {
	batch := NewBatchProcessor(bot.process)

	const window = 3 * time.Second
	go batch.Run(ctx, window)

	return func(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
		msg, ok := u.Message.(*tg.Message)

		if !ok {
			return nil
		}

		if msg.Out {
			return nil
		}

		userID := msg.PeerID.(*tg.PeerUser).UserID
		user, ok := e.Users[userID]
		if !ok {
			peer, err := bot.peers.Find(ctx, storage.PeerKey{Kind: dialogs.User, ID: userID})
			if err != nil {
				logger.Error("Failed to find peer", zap.Int64("user_id", userID), zap.Error(err))
				return nil
			}
			user = peer.User
		}

		if user.FirstName == "Telegram" {
			return nil
		}

		batch.Events <- Event{User: user, Message: msg}

		return nil
	}
}

func (bot Bot) process(ctx context.Context, events []Event) {
	if len(events) == 0 {
		return
	}

	user := events[0].User

	logger.Info("Processing batch", zap.String("username", user.Username), zap.String("first_name", user.FirstName))

	sb := strings.Builder{}
	for i, e := range events {
		switch media := e.Message.Media.(type) {
		case *tg.MessageMediaPhoto:
			sb.WriteString("<PHOTO_ATTACHED>")
			sb.WriteString("<BREAK>")
		case *tg.MessageMediaStory:
			sb.WriteString("<STORY_ATTACHED>")
			sb.WriteString("<BREAK>")
		case *tg.MessageMediaDocument:
			switch {
			case media.Round:
				sb.WriteString("<ROUND_ATTACHED>")
				sb.WriteString("<BREAK>")
			case media.Voice:
				sb.WriteString("<VOICE_ATTACHED>")
				sb.WriteString("<BREAK>")
			case media.Video:
				sb.WriteString("<VIDEO_ATTACHED>")
				sb.WriteString("<BREAK>")
			}
			switch media.Document.(*tg.Document).MimeType {
			case "application/x-tgsticker":
				fmt.Println(media.Document)
				sb.WriteString("<STICKER_ATTACHED")
				sb.WriteString("<BREAK>")
			}
		}

		if len(e.Message.Message) != 0 {
			sb.WriteString(e.Message.Message)
			if i != len(events)-1 {
				sb.WriteString("<BREAK>")
			}
		}
	}

	response, err := llm.Chat(ctx, user.ID, sb.String())
	if err != nil {
		logger.Info(err.Error())
		return
	}

	for s := range strings.SplitSeq(response, "<BREAK>") {
		switch strings.TrimSpace(s) {
		case "<BLOCK>":
			err = bot.blockUser(ctx, user)
		case "<SEND_PHOTO>":
			bot.sendUploadPhotoAction(ctx, user.AsInputPeer())
			time.Sleep(1 * time.Second)
			err = bot.sendTextMessage(ctx, user.AsInputPeer(), s)
		case "<SEND_ROUND>":
			bot.sendRecordVideoAction(ctx, user.AsInputPeer())
			time.Sleep(1 * time.Second)
			err = bot.sendTextMessage(ctx, user.AsInputPeer(), s)
		case "<SEND_VOICE>":
			bot.sendRecordVoiceAction(ctx, user.AsInputPeer())
			time.Sleep(1 * time.Second)
			err = bot.sendTextMessage(ctx, user.AsInputPeer(), s)
		case "<SEND_REACTION>":
			bot.sendEmojiReaction(ctx, user.AsInputPeer(), events[len(events)-1].Message.ID, "❤️")
		case "":
			continue
		default:
			bot.sendTypingAction(ctx, user.AsInputPeer())
			time.Sleep(1 * time.Second)
			err = bot.sendTextMessage(ctx, user.AsInputPeer(), s)
		}

		if err != nil {
			logger.Error("Failed to send response", zap.Error(err))
			return
		}
	}

}

func (bot Bot) sendEmojiReaction(ctx context.Context, peer tg.InputPeerClass, msgID int, emoticon string) error {
	_, err := bot.telegram.API().MessagesSendReaction(ctx, &tg.MessagesSendReactionRequest{
		Peer:     peer,
		MsgID:    msgID,
		Reaction: []tg.ReactionClass{&tg.ReactionEmoji{Emoticon: emoticon}},
	})
	return err
}

func (bot Bot) sendTypingAction(ctx context.Context, peer tg.InputPeerClass) error {
	_, err := bot.telegram.API().MessagesSetTyping(ctx, &tg.MessagesSetTypingRequest{
		Peer:   peer,
		Action: &tg.SendMessageTypingAction{},
	})
	return err
}

func (bot Bot) sendUploadPhotoAction(ctx context.Context, peer tg.InputPeerClass) error {
	_, err := bot.telegram.API().MessagesSetTyping(ctx, &tg.MessagesSetTypingRequest{
		Peer:   peer,
		Action: &tg.SendMessageUploadPhotoAction{},
	})
	return err
}

func (bot Bot) sendRecordVideoAction(ctx context.Context, peer tg.InputPeerClass) error {
	_, err := bot.telegram.API().MessagesSetTyping(ctx, &tg.MessagesSetTypingRequest{
		Peer:   peer,
		Action: &tg.SendMessageRecordVideoAction{},
	})
	return err
}

func (bot Bot) sendRecordVoiceAction(ctx context.Context, peer tg.InputPeerClass) error {
	_, err := bot.telegram.API().MessagesSetTyping(ctx, &tg.MessagesSetTypingRequest{
		Peer:   peer,
		Action: &tg.SendMessageRecordAudioAction{},
	})
	return err
}

func (bot Bot) sendTextMessage(ctx context.Context, peer tg.InputPeerClass, text string) error {
	_, err := bot.telegram.API().MessagesSendMessage(ctx, &tg.MessagesSendMessageRequest{
		Peer:     peer,
		RandomID: rand.Int63(),
		Message:  text,
	})
	return err
}

func (bot Bot) blockUser(ctx context.Context, user *tg.User) error {
	_, err := bot.telegram.API().ContactsBlock(ctx, &tg.ContactsBlockRequest{
		ID: user.AsInputPeer(),
	})
	return err
}
