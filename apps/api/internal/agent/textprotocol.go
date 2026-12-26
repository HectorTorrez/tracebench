package agent

import (
	"cmp"
	"encoding/json"
	"strings"
)

// The command-line agents people already have, such as Claude Code and Codex, take text and
// give text. This is how TraceBench's own tools go through them.

const textProtocol = `

You have these tools, as JSON:
%s

Always answer with a single JSON object and nothing else:
- to use a tool: {"tool": "name", "args": {}}
- to reply to the user: {"reply": "..."}
Use one tool at a time. Its result comes in the next message.`

// readProtocol turns the JSON that textProtocol asks for into a decision. Text
// without it is what the model says to the user.
func (t *Turn) readProtocol() error {
	var in struct {
		Tool  string          `json:"tool"`
		Args  json.RawMessage `json:"args"`
		Reply *string         `json:"reply"`
	}
	from, to := strings.Index(t.Reply, "{"), strings.LastIndex(t.Reply, "}")
	if from < 0 || to < from {
		return nil
	}
	if err := decode(t.Reply[from:to+1], &in); err != nil {
		// Two objects are two calls. Running one would hide the other from the checks.
		if strings.HasPrefix(t.Reply[from:], `{"tool"`) {
			return CaseError{"the model asked for a tool in a way TraceBench can't read"}
		}
		return nil
	}
	switch {
	case in.Tool != "":
		args, ok := callArgs(in.Args)
		if !ok {
			return CaseError{"the model sent invalid arguments for " + in.Tool}
		}
		t.Text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t.Reply[:from]), "```json"))
		t.Thought, t.Call, t.Reply = t.Text, &Call{Name: in.Tool, Args: args}, ""
	case in.Reply != nil:
		t.Reply = strings.TrimSpace(*in.Reply)
	}
	return nil
}

// conversationText writes the conversation as one text, with earlier decisions in the same
// format the model must answer in.
func conversationText(msgs []Message, tools bool) string {
	if len(msgs) == 1 && !tools {
		return msgs[0].Content
	}
	var parts []string
	for _, m := range msgs {
		role, text := m.Role, m.Content
		switch m.Role {
		case "tool":
			if role = "result of " + cmp.Or(m.Name, "the tool"); m.Error {
				role = "error from " + cmp.Or(m.Name, "the tool")
			}
		case "assistant":
			var d Decision
			if decode(m.Content, &d) == nil && d.Call != nil {
				args := d.Call.Args
				if args == nil {
					args = map[string]any{}
				}
				text = strings.TrimSpace(d.Text + "\n" + toJSON(map[string]any{"tool": d.Call.Name, "args": args}))
			}
		}
		parts = append(parts, "["+role+"]\n"+text)
	}
	return strings.Join(parts, "\n\n")
}
