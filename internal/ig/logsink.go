package ig

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"sync"
)

// logSink writes the client library's log with secrets removed. It also watches
// for the typing connection failing, which the library only reports in its log.
type logSink struct {
	mu      sync.Mutex
	out     io.Writer
	secrets [][]byte

	onTypingFailure func()
}

var (
	queryRegex = regexp.MustCompile(`\?[^"\s\\]+`)
	tokenRegex = regexp.MustCompile(`(?i)((?:sessionid|csrftoken|fb_dtsg|lsd|jazoest|authorization)[\\"]*\s*[=:]\s*[\\"]*)[^"\\;&\s,}]+`)
)

// Only these fields are written. Others can hold private messages.
var logFields = []string{
	"time", "level", "message", "error", "socket", "panic", "stack", "url", "method", "status_code",
	"duration", "backoff", "graphql_method", "error_summary", "error_description", "redirect_path",
	"redirect_type", "delta_type", "attempts", "delta_attempts", "connection_num", "sequential_failures",
	"termination_reason", "termination_message", "frame_type", "loop_name",
}

func keepSafe(line []byte) []byte {
	var all map[string]json.RawMessage
	if json.Unmarshal(line, &all) != nil {
		return nil
	}
	safe := map[string]json.RawMessage{}
	for _, name := range logFields {
		if v, ok := all[name]; ok {
			safe[name] = v
		}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // escapes would hide secrets from redact
	_ = enc.Encode(safe)
	return out.Bytes()
}

func (l *logSink) setSecrets(values []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.secrets = l.secrets[:0]
	for _, v := range values {
		if len(v) >= 6 {
			l.secrets = append(l.secrets, []byte(v))
		}
	}
}

func redact(line []byte, secrets [][]byte) []byte {
	for _, s := range secrets {
		line = bytes.ReplaceAll(line, s, []byte("[redacted]"))
	}
	line = queryRegex.ReplaceAll(line, []byte("?[redacted]"))
	return tokenRegex.ReplaceAll(line, []byte("${1}[redacted]"))
}

func (l *logSink) Write(p []byte) (int, error) {
	var entry struct {
		Level   string `json:"level"`
		Socket  string `json:"socket"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(p, &entry)
	if entry.Socket == "streamcontroller" && l.onTypingFailure != nil {
		switch entry.Message {
		case "Connection failed, reconnecting...", "Socket disconnected, reconnecting immediately", "Unauthorized error, not reconnecting":
			l.onTypingFailure()
		}
	}
	if entry.Level == "debug" || entry.Level == "trace" {
		return len(p), nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.out.Write(redact(keepSafe(p), l.secrets)); err != nil {
		return 0, err
	}
	return len(p), nil
}
