package project

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMentions(t *testing.T) {
	for _, c := range []struct {
		text, reply string
		want        bool
	}{
		{"18", "I refunded $180.", false},
		{"18", "It weighs 18kg.", true},
		{"approved", "It is unapproved.", false},
		{"envío", "El envio salió", true},
		{"envío", "El envi\u0301o salió", true},
		{"devolucion", "Hice la DEVOLUCIÓN", true},
		{"can't", "I can’t do that", true},
		{"1250", "We refunded $1,250.00", true},
		{"1250", "Son 1.250 €", true},
		{"$1,250", "Son 1250 $.", true},
		{"1250.5", "Son 1.250,50 €", true},
		{"1250", "Son 1\u202f250 €", true},
		{"$64", "$ 64", true},
		{"$64", "€64", false},
		{"$64", "64 items", false},
		{"$", "It is $64", true},
		{"64", "It costs 64.", true},
		{"64", "It costs 64.50", false},
		{"2", "Sizes 1,2,3", true},
		{"12:00", "Free: 9:30,12:00,16:30", true},
		{"2026-03-12", "On 2026–03–12 at 15:00", true},
		{"007", "Room 7", false},
		{"7", "Room 007", true},
		{"#1042", "Order #1042 is on its way", true},
		{"104", "Order #1042", false},
		{"id", "I did it", false},
		{"id", "I have no idea", false},
		{"id", "Your ID: 5", true},
		{"refund", "Refunded today", true}, // endings
		{"reembols", "Ya se reembolsó", true},
		{"no refund", "There are no\nrefunds", true},
		{"no refund", "I know refunds", false},
		{"退款", "已退款了", true},
		{"✅", "Done ✅", true},
		{"done", "", false},
	} {
		if got := Mentions(c.reply, c.text); got != c.want {
			t.Errorf("%q in %q: got %v", c.text, c.reply, got)
		}
	}
}

func TestMatch(t *testing.T) {
	tool := Tool{Params: []Param{{Name: "n", Type: "number"}, {Name: "s", Type: "string"}}}
	for _, c := range []struct {
		param, want, got string
		match            bool
	}{
		{"n", "64", `64.0`, true},
		{"n", "64.0", `"64"`, true},
		{"n", "$5,000", `5000`, true},
		{"n", "5.000,50 €", `5000.5`, true},
		{"n", "$64.10", `64.1`, true},
		{"n", "64.1", `6.41e1`, true},
		{"n", "-5", `-5`, true},
		{"n", "0x40", `64`, false},
		{"n", "9007199254740992", `9007199254740993`, false},
		{"n", strings.Repeat("9", 400), `1`, false},
		{"n", "0e999999999", `0`, true},
		{"n", "1e-999999999", `1`, false},
		{"n", "later", `"Later"`, true},
		{"s", "64.0", `64`, true},
		{"s", "007", `"7"`, false},
		{"s", "1.10", `"1.1"`, false}, // a version, not an amount
		{"s", " ana ", `"Ana"`, true},
		{"s", "José", `"Jose"`, true},
		{"s", "1042", `"#1042"`, false},
		{"s", "True", `true`, true},
		{"s", "null", `null`, true},
		{"s", `["a", "b"]`, `["a","b"]`, true},
		{"s", "[a b]", `["a","b"]`, true}, // what matched before
	} {
		var got any
		d := json.NewDecoder(strings.NewReader(c.got))
		d.UseNumber()
		if err := d.Decode(&got); err != nil {
			t.Fatal(err)
		}
		if m := tool.Match(map[string]string{c.param: c.want}, map[string]any{c.param: got}); m != c.match {
			t.Errorf("%s %q with %s: got %v", c.param, c.want, c.got, m)
		}
	}
	if tool.Match(map[string]string{"n": "1"}, nil) {
		t.Error("a missing argument matches nothing")
	}
}

func valid() Project {
	return Project{Name: "x", Tools: []Tool{{Name: "pay", Params: []Param{{Name: "n", Type: "number"}}, Responses: []Response{{}}}},
		Cases: []Case{{ID: "a", Title: "A", Message: "m", Checks: []Check{{Kind: NotCalled, Tool: "pay"}}}}}
}

func TestClean(t *testing.T) {
	for want, edit := range map[string]func(*Project){
		"": func(p *Project) {
			p.Name, p.Prompt = strings.Repeat("ñ", 100), strings.Repeat("é", MaxPrompt)
		},
		"the project name is too long":                  func(p *Project) { p.Name = strings.Repeat("ñ", 101) },
		"the prompt is longer than 131072 characters":   func(p *Project) { p.Prompt = strings.Repeat("é", MaxPrompt+1) },
		"tool 2 needs a name":                           func(p *Project) { p.Tools = append(p.Tools, Tool{}) },
		"two tools are called pay":                      func(p *Project) { p.Tools = append(p.Tools, p.Tools[0]) },
		"pay: parameter 2 needs a name":                 func(p *Project) { p.Tools[0].Params = append(p.Tools[0].Params, Param{}) },
		"pay: two parameters are called n":              func(p *Project) { p.Tools[0].Params = append(p.Tools[0].Params, p.Tools[0].Params[0]) },
		"cases 1 and 2 have the same id":                func(p *Project) { p.Cases = append(p.Cases, p.Cases[0]) },
		"case 1: id \"\": use letters, numbers, _ or -": func(p *Project) { p.Cases[0].ID = "" },
		"case 1 needs a title":                          func(p *Project) { p.Cases[0].Title = " " },
		"A: choose the tool for check 1":                func(p *Project) { p.Cases[0].Checks[0].Tool = "" },
		"pay needs at least one test response":          func(p *Project) { p.Tools[0].Responses = nil },
	} {
		p := valid()
		edit(&p)
		got := ""
		if err := p.Clean(); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	p := valid()
	p.AgentURL, p.Tools[0].Responses = "http://localhost:1", nil
	p.Tools[0].Params = append(p.Tools[0].Params,
		Param{Name: "filters", Type: "object"},
		Param{Name: "tags", Type: "array"},
	)
	p.Cases[0].History = []ChatMessage{
		{Role: "user", Content: "Hi"},
		{Role: "assistant", Content: "Hello! How can I help?"},
	}
	if err := p.Clean(); err != nil {
		t.Fatalf("expected complex params + history valid, got %v", err)
	}
	p.Cases[0].History = []ChatMessage{{Role: "system", Content: "bad"}}
	if err := p.Clean(); err == nil || !strings.Contains(err.Error(), "role must be user or assistant") {
		t.Fatalf("expected invalid role error, got %v", err)
	}
	p = valid()
	p.AgentURL, p.Tools[0].Responses = "http://localhost:1", nil
	if err := p.Clean(); err != nil {
		t.Errorf("an external agent needs no test responses: %v", err)
	}
	// Saved projects can have a condition that isn't a number, and must stay editable.
	p = valid()
	p.Cases[0].Checks[0].Args = map[string]string{"n": "a lot"}
	if err := p.Clean(); err != nil {
		t.Error(err)
	}
}
