package mail

import (
	"context"
	"maps"
	"slices"
	"sync"
)

// Recorder is a Sender for tests. It checks messages like SMTP does and keeps
// them in memory. The zero value is ready and safe for concurrent use.
type Recorder struct {
	mu       sync.Mutex
	messages []*Message
}

func (r *Recorder) Send(ctx context.Context, m *Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := m.encode(Address{Address: "recorder@localhost"}); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, m.clone())
	return nil
}

// Messages returns copies of the messages sent so far, oldest first.
func (r *Recorder) Messages() []*Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*Message, len(r.messages))
	for i, m := range r.messages {
		out[i] = m.clone()
	}
	return out
}

func (m *Message) clone() *Message {
	c := *m
	c.To, c.Cc, c.Bcc, c.ReplyTo = slices.Clone(m.To), slices.Clone(m.Cc), slices.Clone(m.Bcc), slices.Clone(m.ReplyTo)
	c.Header = maps.Clone(m.Header)
	c.Attachments = slices.Clone(m.Attachments)
	for i := range c.Attachments {
		c.Attachments[i].Data = slices.Clone(c.Attachments[i].Data)
	}
	return &c
}
