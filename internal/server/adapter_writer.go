package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// adapterWriter observes an in-process provider without buffering an SSE stream.
// It also keeps the public model namespace in JSON responses and SSE chunks.
type adapterWriter struct {
	http.ResponseWriter
	stat       *chatStat
	model      string
	pending    []byte
	headerSent bool
}

func newAdapterWriter(w http.ResponseWriter, stat *chatStat, model string) *adapterWriter {
	return &adapterWriter{ResponseWriter: w, stat: stat, model: model}
}

func (w *adapterWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *adapterWriter) WriteHeader(status int) {
	if w.stat.status != 0 {
		return
	}
	w.stat.status = status
}

func (w *adapterWriter) sendHeader() {
	if !w.headerSent {
		if w.stat.status == 0 {
			w.stat.status = http.StatusOK
		}
		w.ResponseWriter.WriteHeader(w.stat.status)
		w.headerSent = true
	}
}

func (w *adapterWriter) streaming() bool {
	return strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream")
}

func (w *adapterWriter) observe(raw []byte) []byte {
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		return raw
	}
	if _, ok := obj["model"]; ok {
		obj["model"] = w.model
	}
	if usage, ok := obj["usage"].(map[string]any); ok {
		w.stat.usage = ParseUsage(usage)
		w.stat.toks = int(w.stat.usage.CompletionTokens)
	}
	if choices, ok := obj["choices"].([]any); ok {
		for _, choice := range choices {
			if ch, ok := choice.(map[string]any); ok {
				if finish, _ := ch["finish_reason"].(string); finish != "" {
					w.stat.detail.FinishReason = finish
				}
			}
		}
	}
	if e, ok := obj["error"].(map[string]any); ok {
		w.stat.detail.ErrorCode, _ = e["code"].(string)
		w.stat.detail.ErrorMessage, _ = e["message"].(string)
		if w.stat.status < 400 {
			w.stat.status = http.StatusBadGateway
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

func (w *adapterWriter) Write(p []byte) (int, error) {
	if w.stat.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.stat.ttfb == 0 {
		w.stat.ttfb = time.Since(w.stat.start)
	}
	w.pending = append(w.pending, p...)
	if !w.streaming() {
		return len(p), nil
	}
	w.sendHeader()
	for {
		i := bytes.IndexByte(w.pending, '\n')
		if i < 0 {
			break
		}
		line := w.pending[:i+1]
		if bytes.HasPrefix(line, []byte("data: ")) {
			raw := bytes.TrimSpace(line[6:])
			if !bytes.Equal(raw, []byte("[DONE]")) {
				line = append(append([]byte("data: "), w.observe(raw)...), '\n')
			}
		}
		if _, err := w.ResponseWriter.Write(line); err != nil {
			return 0, err
		}
		w.pending = w.pending[i+1:]
	}
	return len(p), nil
}

func (w *adapterWriter) Flush() {
	if w.streaming() {
		w.sendHeader()
		if f, ok := w.ResponseWriter.(http.Flusher); ok {
			f.Flush()
		}
	}
}

func (w *adapterWriter) finish() {
	if !w.streaming() {
		w.pending = w.observe(w.pending)
		w.Header().Del("Content-Length")
	}
	w.sendHeader()
	if len(w.pending) > 0 {
		_, _ = w.ResponseWriter.Write(w.pending)
	}
	w.pending = nil
}
