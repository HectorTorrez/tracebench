package agent

import (
	"regexp"

	"tracebench/internal/project"
)

var (
	reSpanish = regexp.MustCompile(`\b(hola|de|el|la|los|las|un|una|mi|me|en|por|para|que|con|del|puedo|puedes|quiero|quisiera|gracias|pedido|reembols\w*|cita|cuanto|donde|esta)\b`)
	reEnglish = regexp.MustCompile(`\b(hi|the|my|me|a|an|of|to|for|is|it|i|can|could|please|order|refund|appointment|how|where|from|on|at)\b`)
)

// People often write without accents.
func fold(s string) string { return project.Fold(s) }

func isSpanish(s string) bool {
	s = fold(s)
	return len(reSpanish.FindAllString(s, -1)) > len(reEnglish.FindAllString(s, -1))
}

// say answers in the language of a message.
func say(message string) func(en, es string) string {
	if isSpanish(message) {
		return func(_, es string) string { return es }
	}
	return func(en, _ string) string { return en }
}
