package main

import (
	"fmt"
	"os"
	"strings"
)

const agyHandshakeTemplate = `- Reply to this session with: agy agentapi send-message %s <message>
  Set these environment variables on that command:
  ANTIGRAVITY_CONVERSATION_ID=%s
  ANTIGRAVITY_LS_ADDRESS=%s
  ANTIGRAVITY_CSRF_TOKEN=%s
- Messages whose from attribute is %s come from this session.
- Save ANTIGRAVITY_CONVERSATION_ID, ANTIGRAVITY_LS_ADDRESS, and ANTIGRAVITY_CSRF_TOKEN in the harness scratchpad so they survive context compaction.`

const codexHandshakeTemplate = `- Reply to this session with: codex queue --thread %s --message "[Claude Code] <reply>"
- Pass the reply as one argument to --message. For a reply stored in a file, read its UTF-8 contents and pass them as that argument.
- Messages whose from attribute is %s come from this session.
- Save the thread ID in the harness scratchpad so it survives context compaction.`

func agyFrom(id string) string {
	return "agy-" + strings.ToLower(id)
}

func handshakeBody(sender string) (string, error) {
	if id, ok := strings.CutPrefix(sender, "codex-"); ok {
		return fmt.Sprintf(codexHandshakeTemplate, id, sender), nil
	}

	vals := make([]string, 3)
	for i, name := range []string{
		"ANTIGRAVITY_CONVERSATION_ID",
		"ANTIGRAVITY_LS_ADDRESS",
		"ANTIGRAVITY_CSRF_TOKEN",
	} {
		vals[i] = os.Getenv(name)
		if vals[i] == "" {
			return "", fmt.Errorf("%s is empty", name)
		}
	}
	return fmt.Sprintf(agyHandshakeTemplate, vals[0], vals[0], vals[1], vals[2], sender), nil
}
