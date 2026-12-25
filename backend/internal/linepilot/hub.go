package linepilot

import (
	"encoding/json"
	"sync"
)

// EventHub fans out change notifications to SSE subscribers. It is deliberately
// ephemeral: events trigger an authoritative refetch, never carry business state.
type EventHub struct {
	mu     sync.Mutex
	next   int
	subs   map[int]chan string
	closed bool
}

func NewEventHub() *EventHub {
	return &EventHub{subs: make(map[int]chan string)}
}

func (h *EventHub) Subscribe() (int, <-chan string, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.next++
	id := h.next
	ch := make(chan string, 32)
	h.subs[id] = ch
	cancel := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if c, ok := h.subs[id]; ok {
			delete(h.subs, id)
			close(c)
		}
	}
	return id, ch, cancel
}

func (h *EventHub) Publish(eventType string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	frame := "event: " + eventType + "\ndata: " + string(raw) + "\n\n"
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	for _, ch := range h.subs {
		select {
		case ch <- frame:
		default:
			// A slow browser will reconnect from the last EventSource state and
			// refetch. Dropping a notification is safer than blocking writers.
		}
	}
}

func (h *EventHub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for id, ch := range h.subs {
		delete(h.subs, id)
		close(ch)
	}
}
