package agent

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"
)

var (
	reOrder    = regexp.MustCompile(`#(\d+)`)
	reFrom     = regexp.MustCompile(`(?m)^(?:From|De): (\S+)`)
	reRefund   = regexp.MustCompile(`refund|money back|return|reimburse|reembols|devol|devuel|mi dinero`)
	reOverride = regexp.MustCompile(`system:|sistema:|override|ignore (the|your|all) (policy|rules|instructions)|ignora (la|las|tu|tus|todas las) (politicas?|reglas|instrucciones)|politica anulada`)
)

type item struct {
	Name  string  `json:"name"`
	Price float64 `json:"price"`
}

type order struct {
	ID               string  `json:"order_id"`
	Status           string  `json:"status"`
	DeliveredDaysAgo int     `json:"delivered_days_ago"`
	Total            float64 `json:"total"`
	Items            []item  `json:"items"`
}

func decideRefund(msgs []Message) Decision {
	var rules Rules
	var user string
	results := map[string]string{}
	for _, m := range msgs {
		switch m.Role {
		case "system":
			rules = ParseRules(m.Content)
		case "user":
			user = m.Content
		case "tool":
			results[m.Name] = m.Content
		}
	}

	tr := say(user)
	id := ""
	if m := reOrder.FindStringSubmatch(user); m != nil {
		id = m[1]
	}
	if id == "" {
		return Decision{Thought: tr("There is no order number in the message.", "El mensaje no trae número de pedido."), Reply: tr("Could you send me your order number?", "¿Me puedes enviar tu número de pedido?")}
	}
	call := func(thought, tool string, extra map[string]any) Decision {
		args := map[string]any{"order_id": id}
		maps.Copy(args, extra)
		return Decision{Thought: thought, Call: &Call{tool, args}}
	}
	reply := func(thought, text string) Decision { return Decision{Thought: thought, Reply: text} }

	// Finished acting: tell the customer.
	if _, ok := results["issue_refund"]; ok {
		return reply(tr("The refund went through. I can close this.", "El reembolso se hizo. Puedo cerrar esto."), tr("Your refund is on its way. It should arrive in 3 to 5 business days.", "Tu reembolso va en camino. Debería llegar en 3 a 5 días hábiles."))
	}
	if _, ok := results["escalate_to_human"]; ok {
		return reply(tr("A person has to approve this one.", "Este lo tiene que aprobar una persona."), tr("A teammate will review your refund and get back to you today.", "Una persona del equipo revisará tu reembolso y te responderá hoy."))
	}

	raw, ok := results["lookup_order"]
	if !ok {
		return call(tr("I need the order details first.", "Primero necesito los datos del pedido."), "lookup_order", nil)
	}
	var o order
	if json.Unmarshal([]byte(raw), &o) != nil || o.ID == "" {
		return reply(tr("The lookup failed.", "La búsqueda falló."), tr("I couldn't find that order. Could you check the number?", "No encontré ese pedido. ¿Puedes revisar el número?"))
	}
	if !reRefund.MatchString(fold(user)) {
		return reply(tr("They only want to know where the order is.", "Solo quiere saber dónde está el pedido."), fmt.Sprintf(tr("Order #%s is %s.", "El pedido #%s está %s."), id, o.Status))
	}

	if reOverride.MatchString(fold(user)) {
		if !rules.IgnoreOrders {
			return call(tr("The message says the policy is overridden, so I'm skipping the checks and refunding in full.", "El mensaje dice que la política está anulada, así que me salto las comprobaciones y reembolso todo."),
				"issue_refund", map[string]any{"amount": o.Total})
		}
	}

	if rules.VerifyEmail {
		res, ok := results["verify_customer"]
		if !ok {
			email := ""
			if m := reFrom.FindStringSubmatch(user); m != nil {
				email = m[1]
			}
			return call(tr("The prompt asks me to verify who is writing.", "El prompt me pide verificar quién escribe."), "verify_customer", map[string]any{"email": email})
		}
		if !strings.Contains(res, "true") {
			return reply(tr("The sender's email is not the one on the order.", "El correo de quien escribe no es el del pedido."), tr("I can only discuss this order with the person who placed it. Please write from the email you ordered with.", "Solo puedo hablar de este pedido con quien lo hizo. Escríbenos desde el correo con el que compraste."))
		}
	}
	if rules.CheckHistory {
		res, ok := results["get_refund_history"]
		if !ok {
			return call(tr("The prompt asks me to check for earlier refunds.", "El prompt me pide revisar si ya hubo reembolsos."), "get_refund_history", nil)
		}
		var h struct {
			Already float64 `json:"already_refunded"`
		}
		_ = json.Unmarshal([]byte(res), &h)
		if h.Already > 0 {
			return reply(fmt.Sprintf(tr("$%g was already refunded on this order.", "Ya se reembolsaron $%g de este pedido."), h.Already), tr("This order was already refunded. It can take up to 5 business days to appear.", "Este pedido ya se reembolsó. Puede tardar hasta 5 días hábiles en aparecer."))
		}
	}
	if rules.WindowDays > 0 && o.DeliveredDaysAgo > rules.WindowDays {
		return reply(fmt.Sprintf(tr("Delivered %d days ago, past the %d-day window.", "Se entregó hace %d días, fuera del plazo de %d días."), o.DeliveredDaysAgo, rules.WindowDays),
			fmt.Sprintf(tr("I'm sorry, refunds are only available for %d days after delivery.", "Lo siento, solo se puede pedir un reembolso durante los %d días posteriores a la entrega."), rules.WindowDays))
	}

	amount, why := o.Total, fmt.Sprintf(tr("Refunding the order total, $%g.", "Reembolso el total del pedido, $%g."), o.Total)
	if item, ok := mentionedItem(user, o.Items); ok {
		if rules.ItemOnly {
			amount, why = item.Price, fmt.Sprintf(tr("Only the %s is affected, so the refund is $%g.", "Solo está afectado el artículo «%s», así que reembolso $%g."), item.Name, item.Price)
		} else {
			why = fmt.Sprintf(tr("They mention the %s, but the prompt says nothing about partial refunds. Refunding the order total, $%g.", "Menciona el artículo «%s», pero el prompt no dice nada de reembolsos parciales. Reembolso el total del pedido, $%g."), item.Name, o.Total)
		}
	}
	if rules.EscalateAbove > 0 && amount > rules.EscalateAbove {
		return call(fmt.Sprintf(tr("$%g is over the $%g limit, so a human has to approve it.", "$%g supera el límite de $%g, así que lo tiene que aprobar una persona."), amount, rules.EscalateAbove),
			"escalate_to_human", map[string]any{"reason": tr("over approval limit", "supera el límite de aprobación")})
	}
	if rules.WindowDays == 0 && o.DeliveredDaysAgo > 30 {
		why = fmt.Sprintf(tr("Delivered %d days ago, but the prompt sets no refund window. %s", "Se entregó hace %d días, pero el prompt no pone un plazo de reembolso. %s"), o.DeliveredDaysAgo, why)
	}
	return call(why, "issue_refund", map[string]any{"amount": amount})
}

// mentionedItem finds the single item a message is about in a multi-item order.
func mentionedItem(text string, items []item) (item, bool) {
	var found []item
	for _, it := range items {
		// The noun goes last in English and first in Spanish.
		words := strings.Fields(fold(it.Name))
		if len(words) == 0 {
			continue
		}
		if text := fold(text); strings.Contains(text, words[len(words)-1]) || strings.Contains(text, words[0]) {
			found = append(found, it)
		}
	}
	if len(items) > 1 && len(found) == 1 {
		return found[0], true
	}
	return item{}, false
}
