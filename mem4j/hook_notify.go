package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const notificationFileName = "mem4j-notifications.jsonl"

type notificationEntry struct {
	Timestamp string `json:"ts"`
	Text      string `json:"text"`
}

func notificationPathForState(statePath string) string {
	if statePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(statePath), notificationFileName)
}

func appendNotification(path, text string, now time.Time) error {
	text = strings.TrimSpace(normalizeText(text))
	if path == "" || text == "" {
		return nil
	}
	return appendJSONLFile(path, notificationEntry{
		Timestamp: now.UTC().Format(time.RFC3339),
		Text:      text,
	})
}

func appendJSONLFile(path string, v any) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create directory for %s: %w", path, err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(buf.Bytes())
	return err
}

// consumeJSONLQueue atomically renames the queue file before reading so a
// concurrent writer creates a fresh file rather than racing with deletion.
func consumeJSONLQueue[T any](path string, keep func(T) bool) ([]T, error) {
	if path == "" {
		return nil, nil
	}
	tmpPath := fmt.Sprintf("%s.reading-%d-%d", path, os.Getpid(), time.Now().UnixNano())
	if err := renameWithRetry(path, tmpPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = os.Remove(tmpPath) }()

	f, err := os.Open(tmpPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var entries []T
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var e T
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		if keep == nil || keep(e) {
			entries = append(entries, e)
		}
	}
	if err := scanner.Err(); err != nil {
		return entries, err
	}
	return entries, nil
}

func consumeNotifications(path string) ([]notificationEntry, error) {
	return consumeJSONLQueue(path, func(e notificationEntry) bool {
		return strings.TrimSpace(e.Text) != ""
	})
}

func formatNotificationBlock(entries []notificationEntry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("다음은 백그라운드 갈무리 워커가 사용자 공유 기억 저장소(mem4j)에 반영한 알림이다.\n\n")
	for _, e := range entries {
		if e.Timestamp != "" {
			fmt.Fprintf(&b, "- [%s] %s\n", e.Timestamp, strings.TrimSpace(e.Text))
		} else {
			fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(e.Text))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func prependNotificationBlock(notifBlock, body string) string {
	if notifBlock == "" {
		return body
	}
	if body == "" {
		return notifBlock
	}
	return notifBlock + "\n\n" + body
}
