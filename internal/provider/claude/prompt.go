package claude

import "encoding/json"

// PromptReply answers UserPromptSubmit. A block gives the reason and asks
// Claude Code not to repeat the prompt in it; a warning is only a message to the
// user. Neither adds anything to what the model sees.
func (Adapter) PromptReply(block bool, message string) []byte {
	type specific struct {
		HookEventName          string `json:"hookEventName"`
		SuppressOriginalPrompt bool   `json:"suppressOriginalPrompt"`
	}
	reply := struct {
		Decision           string    `json:"decision,omitempty"`
		Reason             string    `json:"reason,omitempty"`
		HookSpecificOutput *specific `json:"hookSpecificOutput,omitempty"`
		SystemMessage      string    `json:"systemMessage,omitempty"`
	}{}
	if block {
		reply.Decision, reply.Reason = "block", message
		reply.HookSpecificOutput = &specific{HookEventName: "UserPromptSubmit", SuppressOriginalPrompt: true}
	} else {
		reply.SystemMessage = message
	}
	out, err := json.Marshal(reply)
	if err != nil {
		return nil // lets the prompt through
	}
	return out
}
