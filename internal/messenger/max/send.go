package max

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/internal/messenger"
	"GitHub-GitLab-Notifier/internal/notify"
)

// button is an inline keyboard button.
type button struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	URL     string `json:"url,omitempty"`
	Payload string `json:"payload,omitempty"`
}

type attachment struct {
	Type    string `json:"type"`
	Payload any    `json:"payload"`
}

type keyboard struct {
	Buttons [][]button `json:"buttons"`
}

type replyLink struct {
	Type string `json:"type"`
	Mid  string `json:"mid"`
}

// newMessage is a message body as MAX takes it. Attachments is nil to
// leave them as they are and empty to remove them.
type newMessage struct {
	Text        string       `json:"text"`
	Format      string       `json:"format"`
	Attachments []attachment `json:"attachments"`
	Link        *replyLink   `json:"link,omitempty"`
}

func withKeyboard(rows [][]button) []attachment {
	if len(rows) == 0 {
		return []attachment{}
	}
	return []attachment{{Type: "inline_keyboard", Payload: keyboard{Buttons: rows}}}
}

func linkRow(bs []notify.Button) [][]button {
	if len(bs) == 0 {
		return nil
	}
	row := make([]button, 0, len(bs))
	for _, b := range bs {
		row = append(row, button{Type: "link", Text: b.Label, URL: b.URL})
	}
	return [][]button{row}
}

func choiceRows(choices [][]messenger.Choice) [][]button {
	var rows [][]button
	for _, cs := range choices {
		var row []button
		for _, c := range cs {
			row = append(row, button{Type: "callback", Text: truncate(c.Label, 128), Payload: c.Data})
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

// post sends a message to a chat and returns it.
func (m *Max) post(ctx context.Context, chatID string, msg newMessage) (*message, error) {
	q := url.Values{"chat_id": {chatID}, "disable_link_preview": {"true"}}
	var out struct {
		Message message `json:"message"`
	}
	if err := m.c.do(ctx, http.MethodPost, "/messages", q, msg, &out); err != nil {
		return nil, classify(err)
	}
	return &out.Message, nil
}

// Send implements messenger.Messenger. MAX has no threads and one look.
func (m *Max) Send(ctx context.Context, t messenger.Target, _ string, lang i18n.Lang, n notify.Notification) ([]notify.Attempt, error) {
	r := Render(lang, n)
	var atts []attachment
	if rows := linkRow(r.Buttons); rows != nil {
		atts = withKeyboard(rows)
	}
	body := newMessage{Text: r.Text, Format: FormatHTML, Attachments: atts}
	var attempts []notify.Attempt
	send := func() error {
		msg, err := m.post(ctx, t.ChatID, body)
		id := ""
		if msg != nil {
			id = msg.Body.Mid
		}
		attempts = append(attempts, notify.Attempt{Format: FormatHTML, Err: err, MessageID: id})
		return err
	}
	if t.ReplyTo != "" {
		body.Link = &replyLink{Type: "reply", Mid: t.ReplyTo}
	}
	err := send()
	if body.Link != nil && (errors.Is(err, messenger.ErrRejected) || errors.Is(err, messenger.ErrChatGone)) {
		// The message replied to may be gone, which MAX can report like a
		// missing chat. Only a second refusal is about the chat.
		body.Link = nil
		err = send()
	}
	return attempts, err
}

var _ messenger.NotificationEditor = (*Max)(nil)

func (m *Max) EditNotification(ctx context.Context, _ messenger.Target, ref messenger.MessageRef, lang i18n.Lang, n notify.Notification) ([]notify.Attempt, error) {
	r := Render(lang, n)
	atts := []attachment{}
	if rows := linkRow(r.Buttons); rows != nil {
		atts = withKeyboard(rows)
	}
	err := m.c.do(ctx, http.MethodPut, "/messages", url.Values{"message_id": {ref.ID}},
		newMessage{Text: r.Text, Format: FormatHTML, Attachments: atts}, nil)
	var ae *apiError
	if errors.As(err, &ae) && (ae.Status == http.StatusNotFound || ae.Code == "message.not.found" || (ae.Status == http.StatusOK && ae.Code == "not.found")) {
		err = fmt.Errorf("%w: %w", messenger.ErrMessageNotFound, err)
	} else {
		err = classify(err)
	}
	return []notify.Attempt{{Format: FormatHTML, MessageID: ref.ID, Err: err}}, err
}

// Reply implements messenger.Messenger. MAX has no messages seen by one
// user only; a reply with buttons quotes the command, so a press can be
// matched to whoever sent it.
func (m *Max) Reply(ctx context.Context, c messenger.Command, r messenger.Reply) (any, error) {
	msg := newMessage{Text: fitHTML(r.Text), Format: FormatHTML}
	if rows := choiceRows(r.Choices); rows != nil {
		msg.Attachments = withKeyboard(rows)
		if cmd, ok := c.Ref.(*message); ok && cmd.Body.Mid != "" {
			msg.Link = &replyLink{Type: "reply", Mid: cmd.Body.Mid}
		}
	}
	return m.post(ctx, c.ChatID, msg)
}

func stateOf(p messenger.Press) (*pressState, error) {
	s, ok := p.Ref.(*pressState)
	if !ok || s == nil {
		return nil, errors.New("max: the press has no callback")
	}
	return s, nil
}

// answer posts an answer to a callback.
func (m *Max) answer(ctx context.Context, s *pressState, body any) error {
	err := m.c.do(ctx, http.MethodPost, "/answers", url.Values{"callback_id": {s.callbackID}}, body, nil)
	if err == nil {
		s.mu.Lock()
		s.answered = true
		s.mu.Unlock()
	}
	return classify(err)
}

// Edit implements messenger.Messenger: the answer to the callback replaces
// the message, keeping the command it quotes. When MAX refuses the answer,
// the message is edited directly.
func (m *Max) Edit(ctx context.Context, p messenger.Press, r messenger.Reply) error {
	s, err := stateOf(p)
	if err != nil {
		return err
	}
	msg := newMessage{Text: fitHTML(r.Text), Format: FormatHTML, Attachments: withKeyboard(choiceRows(r.Choices))}
	if s.msg != nil && s.msg.Link != nil && s.msg.Link.Type == "reply" && s.msg.Link.Message != nil {
		msg.Link = &replyLink{Type: "reply", Mid: s.msg.Link.Message.Mid}
	}
	err = m.answer(ctx, s, map[string]any{"message": msg})
	if err == nil || !errors.Is(err, messenger.ErrRejected) || s.msg == nil || s.msg.Body.Mid == "" {
		return err
	}
	// MAX refuses the answer to an old callback; the message itself can
	// still be edited.
	msg.Link = nil
	if err := m.c.do(ctx, http.MethodPut, "/messages", url.Values{"message_id": {s.msg.Body.Mid}}, msg, nil); err != nil {
		return classify(err)
	}
	s.mu.Lock()
	s.answered = true
	s.mu.Unlock()
	return nil
}

// Answer implements messenger.Messenger: text goes to the presser as a
// one-time notification. MAX has no alert dialogs, so alert is ignored;
// an empty answer after an Edit has nothing left to do.
func (m *Max) Answer(ctx context.Context, p messenger.Press, text string, _ bool) error {
	s, err := stateOf(p)
	if err != nil {
		return err
	}
	if text == "" {
		s.mu.Lock()
		done := s.answered
		s.mu.Unlock()
		if done {
			return nil
		}
		// MAX takes an answer with something in it; a press nothing came
		// of still gets one, so the button stops waiting.
		text = "✓"
	}
	return m.answer(ctx, s, map[string]any{"notification": text})
}
