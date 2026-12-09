package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	"github.com/mymmrac/telego/telegoutil"
)

var _ messenger.NotificationEditor = (*Telegram)(nil)

func (t *Telegram) EditNotification(ctx context.Context, to messenger.Target, ref messenger.MessageRef, lang i18n.Lang, n notify.Notification) ([]notify.Attempt, error) {
	chat, err := chatID(to.ChatID)
	if err != nil {
		return nil, err
	}
	id, err := strconv.Atoi(ref.ID)
	if err != nil || id <= 0 {
		return nil, messenger.ErrMessageNotFound
	}
	var attempts []notify.Attempt
	edit := func(format string, params *telego.EditMessageTextParams) error {
		params.ChatID, params.MessageID = telegoutil.ID(chat), id
		_, err := t.api.EditMessageText(ctx, params)
		err = t.redact(editError(err))
		t.contact(err)
		attempts = append(attempts, notify.Attempt{Format: format, MessageID: ref.ID, Err: err})
		return err
	}
	if ref.Format == notify.FormatRich && t.RichAvailable() {
		err = edit(notify.FormatRich, &telego.EditMessageTextParams{RichMessage: &telego.InputRichMessage{HTML: RenderRich(lang, n), SkipEntityDetection: true}})
		if messenger.Classify(err) != messenger.ClassRejected {
			return attempts, err
		}
	}
	text, keyboard := RenderClassic(lang, n)
	params := &telego.EditMessageTextParams{Text: text, ParseMode: telego.ModeHTML,
		LinkPreviewOptions: &telego.LinkPreviewOptions{IsDisabled: true}, ReplyMarkup: urlKeyboard(keyboard)}
	// An empty keyboard clears link buttons left by an earlier rendering.
	if params.ReplyMarkup == nil {
		params.ReplyMarkup = &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{}}
	}
	err = edit(notify.FormatClassic, params)
	if err != nil && len(keyboard) > 0 && buttonURLRefused(err) {
		params.Text = text + buttonLinks(keyboard)
		params.ReplyMarkup = &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{}}
		err = edit(notify.FormatClassic, params)
	}
	return attempts, err
}

func editError(err error) error {
	var ae *telegoapi.Error
	if errors.As(err, &ae) && ae.ErrorCode == 400 {
		description := strings.ToLower(ae.Description)
		if strings.Contains(description, "message is not modified") {
			return nil
		}
		if strings.Contains(description, "message to edit not found") || strings.Contains(description, "message can't be edited") {
			return fmt.Errorf("%w: %w", messenger.ErrMessageNotFound, err)
		}
	}
	return classify(err)
}
