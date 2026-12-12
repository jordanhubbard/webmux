package recovery

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"time"
)

const openCodeAdviceWatchLimit = 16

// OpenCodeStepReceipt describes one native model step observed on a continuous
// event stream for the same private backend. It is not a task completion.
type OpenCodeStepReceipt struct {
	Assistant string `json:"assistant"`
	Delivered uint64 `json:"delivered_seq"`
	Started   uint64 `json:"started_seq"`
	Settled   uint64 `json:"settled_seq"`
	Outcome   string `json:"outcome"`
}

var openCodeAssistantID = regexp.MustCompile(`^msg_[A-Za-z0-9_-]{1,124}$`)

func (r OpenCodeStepReceipt) valid() bool {
	return openCodeAssistantID.MatchString(r.Assistant) && r.Delivered < r.Started &&
		r.Started < r.Settled && (r.Outcome == "completed" || r.Outcome == "failed")
}

// Confirm the exact assistant's terminal state. A later assistant or an
// aggregate cursor without its event stream cannot replace this evidence.
func (o *openCodeObserver) confirmAdviceStep(ctx context.Context, step OpenCodeStepReceipt) bool {
	var message struct {
		ID     string
		Type   string
		Finish string
		Error  json.RawMessage
		Time   struct{ Completed *int64 }
	}
	_, err := o.request(ctx, http.MethodGet, "/api/session/"+url.PathEscape(o.session)+"/message/"+url.PathEscape(step.Assistant), nil, &message)
	if err != nil || message.ID != step.Assistant || message.Type != "assistant" || message.Time.Completed == nil {
		return false
	}
	failed := len(message.Error) != 0 && !bytes.Equal(message.Error, []byte("null"))
	if step.Outcome == "failed" {
		return failed
	}
	return message.Finish != "" && message.Finish != "error" && !failed
}

type openCodeAdviceWatches struct {
	mu     sync.Mutex
	closed bool
	watch  []*openCodeAdviceWatch
}

type openCodeAdviceWatch struct {
	entry     string
	cancel    context.CancelFunc
	mu        sync.Mutex
	result    *OpenCodeStepReceipt
	connected bool
}

func (w *openCodeAdviceWatches) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	for _, watch := range w.watch {
		watch.cancel()
	}
	w.watch = nil
}

func (w *openCodeAdviceWatches) receipt(entry string) (*OpenCodeStepReceipt, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, watch := range w.watch {
		if watch.entry == entry {
			watch.mu.Lock()
			defer watch.mu.Unlock()
			if watch.result != nil {
				copy := *watch.result
				return &copy, true
			}
			return nil, watch.connected
		}
	}
	return nil, false
}

// Begin before the native POST, so even an immediate delivery can be seen.
// Observation is optional and never grants permission to send.
func (w *openCodeAdviceWatches) begin(ctx context.Context, o *openCodeObserver, entry string) context.CancelFunc {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return func() {}
	}
	for _, watch := range w.watch {
		if watch.entry == entry {
			w.mu.Unlock()
			return func() {}
		}
	}
	if len(w.watch) == openCodeAdviceWatchLimit {
		w.watch[0].cancel()
		w.watch = w.watch[1:]
	}
	streamCtx, cancel := context.WithCancel(context.Background())
	watch := &openCodeAdviceWatch{entry: entry, cancel: cancel}
	w.watch = append(w.watch, watch)
	w.mu.Unlock()
	ready := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer cancel()
		defer func() {
			watch.mu.Lock()
			watch.connected = false
			watch.mu.Unlock()
		}()
		watch.observe(streamCtx, o, ready)
	}()
	// Keep the existing dispatch available when the event route is slow or
	// unavailable. A stream opened after the send cannot prove its outcome.
	wait, stop := context.WithTimeout(ctx, 250*time.Millisecond)
	defer stop()
	select {
	case <-ready:
	case <-finished:
	case <-wait.Done():
		cancel()
	}
	return cancel
}

type openCodeStepEvent struct {
	Type    string `json:"type"`
	Durable *struct {
		Aggregate string `json:"aggregateID"`
		Sequence  uint64 `json:"seq"`
	} `json:"durable"`
	Data struct {
		Session   string `json:"sessionID"`
		Advice    string `json:"inboxID"`
		Assistant string `json:"assistantMessageID"`
	} `json:"data"`
}

func (w *openCodeAdviceWatch) observe(ctx context.Context, o *openCodeObserver, ready chan<- struct{}) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+"/api/event", nil)
	if err != nil {
		return
	}
	req.SetBasicAuth("opencode", o.password)
	req.Header.Set("Accept", "text/event-stream")
	client := *o.client
	client.Timeout = 0
	res, err := client.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != http.StatusOK || media != "text/event-stream" {
		return
	}
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 4096), 128<<10)
	var payload []byte
	var connected bool
	step := openCodeStepSequence{entry: w.entry}
	for scanner.Scan() {
		line := scanner.Bytes()
		if bytes.HasPrefix(line, []byte("data:")) {
			content := bytes.TrimPrefix(line[5:], []byte(" "))
			if len(payload)+len(content)+1 > 128<<10 {
				return
			}
			payload = append(payload, content...)
			payload = append(payload, '\n')
			continue
		}
		if len(line) != 0 || len(payload) == 0 {
			continue
		}
		var event openCodeStepEvent
		if json.Unmarshal(payload, &event) != nil {
			return
		}
		payload = payload[:0]
		if !connected {
			if event.Type == "server.connected" {
				connected = true
				w.mu.Lock()
				w.connected = true
				w.mu.Unlock()
				close(ready)
			}
			continue
		}
		if event.Durable == nil || event.Durable.Aggregate != o.session {
			continue
		}
		if event.Data.Session != o.session || !step.observe(event) {
			return
		}
		if step.receipt.Outcome != "" {
			w.mu.Lock()
			w.result = &step.receipt
			w.mu.Unlock()
			return
		}
	}
}

type openCodeStepSequence struct {
	entry     string
	delivered bool
	retrying  bool
	last      uint64
	receipt   OpenCodeStepReceipt
}

func (s *openCodeStepSequence) observe(event openCodeStepEvent) bool {
	seq := event.Durable.Sequence
	if !s.delivered {
		if event.Type == "session.inbox.delivered" && event.Data.Advice == s.entry {
			s.delivered = true
			s.last = seq
			s.receipt.Delivered = seq
		}
		return true
	}
	if seq <= s.last || seq-s.last != 1 {
		return false
	}
	s.last = seq
	if s.receipt.Assistant == "" {
		if event.Type == "session.inbox.delivered" {
			return event.Data.Advice != "" && event.Data.Advice != s.entry
		}
		if event.Type != "session.step.started" || !openCodeAssistantID.MatchString(event.Data.Assistant) {
			return false
		}
		s.receipt.Assistant = event.Data.Assistant
		s.receipt.Started = seq
		return true
	}
	if event.Data.Assistant != "" && event.Data.Assistant != s.receipt.Assistant {
		return false
	}
	switch event.Type {
	case "session.inbox.delivered", "session.execution.started", "session.execution.interrupted", "session.execution.failed", "session.execution.succeeded":
		return false
	case "session.retry.scheduled":
		s.retrying = event.Data.Assistant == s.receipt.Assistant
		return s.retrying
	case "session.step.started":
		sameAttempt := s.retrying && event.Data.Assistant == s.receipt.Assistant
		s.retrying = false
		return sameAttempt
	case "session.step.ended", "session.step.failed":
		if s.retrying || event.Data.Assistant != s.receipt.Assistant {
			return false
		}
		s.receipt.Outcome = "completed"
		if event.Type == "session.step.failed" {
			s.receipt.Outcome = "failed"
		}
		s.receipt.Settled = seq
		return s.receipt.valid()
	}
	return true
}
