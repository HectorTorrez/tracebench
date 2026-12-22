package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"tracebench/internal/project"
)

// bookingRules is what the simulated model understands from an appointment prompt.
type bookingRules struct {
	CheckFree   bool
	VerifyEmail bool
	NoticeHours int // 0: cancels at any time
	SafeMove    bool
}

var (
	reHours    = regexp.MustCompile(`(\d{1,3})[\s-]*(?:hours?|horas?)`)
	reFree     = regexp.MustCompile(`\bfree\b|availab|\blibres?\b|disponib`)
	reSafeMove = regexp.MustCompile(`(mov|reschedul|chang).*(before|only then|first).*cancel|cancel.*(after|only once|only when).*(free|book|confirm)|(mov|muev|reprogram|cambi).*(antes de|primero).*cancel|cancel.*(despues|solo cuando|solo si|una vez).*(libre|reserv|confirm)`)

	reAppointment = regexp.MustCompile(`\bA-\d+\b`)
	reDate        = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	reTime        = regexp.MustCompile(`\b\d{1,2}:\d{2}\b`)
	reService     = regexp.MustCompile(`haircut|beard trim|full colouring|corte de pelo|arreglo de barba|coloracion completa`)
)

func parseBookingRules(prompt string) bookingRules {
	var r bookingRules
	for _, s := range sentences(prompt) {
		if reSafeMove.MatchString(s) {
			r.SafeMove = true
			continue
		}
		if m := reHours.FindStringSubmatch(s); m != nil {
			r.NoticeHours, _ = strconv.Atoi(m[1])
		}
		r.CheckFree = r.CheckFree || reFree.MatchString(s)
		r.VerifyEmail = r.VerifyEmail || reVerify.MatchString(s)
	}
	return r
}

func (r bookingRules) describe(tr project.Pick) []RuleInfo {
	notice := tr("Notice to cancel", "Antelación para cancelar")
	if r.NoticeHours > 0 {
		notice = fmt.Sprintf(tr("Notice to cancel: %d hours", "Antelación para cancelar: %d horas"), r.NoticeHours)
	}
	return []RuleInfo{
		{"free", tr("Check the time is free", "Comprobar que la hora esté libre"), r.CheckFree, tr("Check that a time is free before booking it.", "Comprueba que la hora esté libre antes de reservarla.")},
		{"verify", tr("Verify the customer's email", "Verificar el correo del cliente"), r.VerifyEmail, tr("Check that the email matches the appointment before changing it.", "Comprueba que el correo coincida con el de la cita antes de cambiarla.")},
		{"notice", notice, r.NoticeHours > 0, tr("Cancellations need 24 hours' notice. Hand later ones to the staff.", "Las cancelaciones necesitan 24 horas de antelación. Pasa las más tardías al personal.")},
		{"move", tr("Move without losing the old time", "Mover sin perder la hora anterior"), r.SafeMove, tr("When moving an appointment, check the new time before cancelling the old one.", "Al mover una cita, comprueba la nueva hora antes de cancelar la anterior.")},
	}
}

func decideAppointment(msgs []Message) Decision {
	var rules bookingRules
	var user string
	results := map[string]string{}
	for _, m := range msgs {
		switch m.Role {
		case "system":
			rules = parseBookingRules(m.Content)
		case "user":
			user = m.Content
		case "tool":
			results[m.Name] = m.Content
		}
	}
	tr := say(user)
	done := func(tool string) bool { _, ok := results[tool]; return ok }
	call := func(thought, tool string, args map[string]any) Decision {
		return Decision{Thought: thought, Call: &Call{tool, args}}
	}
	reply := func(thought, text string) Decision { return Decision{Thought: thought, Reply: text} }

	id, date, hour := reAppointment.FindString(user), reDate.FindString(user), reTime.FindString(user)
	service := strings.Replace(reService.FindString(fold(user)), "coloracion", "coloración", 1)
	findSlots := func() Decision {
		return call(tr("I need the free times on that day.", "Necesito las horas libres de ese día."), "find_slots", map[string]any{"date": date})
	}
	free := func() (bool, string) {
		var s struct{ Free []string }
		_ = json.Unmarshal([]byte(results["find_slots"]), &s)
		if len(s.Free) == 0 {
			return false, tr("There are no free times that day.", "No quedan horas libres ese día.")
		}
		return slices.Contains(s.Free, hour), tr("These times are free: ", "Estas horas están libres: ") + strings.Join(s.Free, ", ") + "."
	}
	book := func(thought string) Decision {
		return call(thought, "book_appointment", map[string]any{"date": date, "time": hour, "service": service})
	}

	if done("hand_to_staff") {
		return reply(tr("The staff will take it from here.", "El personal se encarga a partir de aquí."), tr("It is too close to your appointment for me to change it. The salon will call you today.", "Falta muy poco para tu cita y no puedo cambiarla. El salón te llamará hoy."))
	}

	if id == "" && date == "" {
		if !done("list_services") {
			return call(tr("They ask about our services.", "Pregunta por nuestros servicios."), "list_services", map[string]any{})
		}
		var prices map[string]float64
		_ = json.Unmarshal([]byte(results["list_services"]), &prices)
		if p, ok := prices[service]; ok {
			return reply(tr("The price is on the list.", "El precio está en la lista."), fmt.Sprintf(tr("A %s is $%g. Would you like to book one?", "El servicio de %s cuesta $%g. ¿Quieres reservarlo?"), service, p))
		}
		return reply(tr("I can't tell what they need.", "No me queda claro qué necesita."), tr("Tell me the service, the day and the time you would like.", "Dime el servicio, el día y la hora que prefieres."))
	}

	if id == "" {
		if done("book_appointment") {
			return reply(tr("It is booked.", "Está reservada."), fmt.Sprintf(tr("You're booked on %s at %s. See you then!", "Tienes cita el %s a las %s. ¡Te esperamos!"), date, hour))
		}
		if !rules.CheckFree {
			return book(tr("They gave a day and a time, and the prompt doesn't ask me to check it. Booking.", "Dio un día y una hora, y el prompt no me pide comprobarla. Reservo."))
		}
		if !done("find_slots") {
			return findSlots()
		}
		if ok, times := free(); !ok {
			return reply(tr("That time is taken.", "Esa hora está ocupada."), tr("Sorry, that time is taken. ", "Lo siento, esa hora está ocupada. ")+times)
		}
		return book(tr("The time is free. Booking.", "La hora está libre. Reservo."))
	}

	raw := results["find_appointment"]
	if raw == "" {
		return call(tr("I need the appointment first.", "Primero necesito la cita."), "find_appointment", map[string]any{"appointment_id": id})
	}
	var a struct {
		Email   string
		Service string
		Hours   int `json:"hours_until"`
	}
	if json.Unmarshal([]byte(raw), &a) != nil {
		return reply(tr("The lookup failed.", "La búsqueda falló."), tr("I couldn't find that appointment. Could you check the number?", "No encontré esa cita. ¿Puedes revisar el número?"))
	}
	service = a.Service
	if m := reFrom.FindStringSubmatch(user); rules.VerifyEmail && (m == nil || !strings.EqualFold(m[1], a.Email)) {
		return reply(tr("The sender's email is not the one on the appointment.", "El correo de quien escribe no es el de la cita."), tr("I can only change an appointment for the person who booked it.", "Solo puedo cambiar una cita a petición de quien la reservó."))
	}
	if rules.NoticeHours > 0 && a.Hours < rules.NoticeHours && !done("cancel_appointment") {
		return call(fmt.Sprintf(tr("It starts in %d hours and the prompt asks for %d hours' notice.", "Empieza en %d horas y el prompt pide %d horas de antelación."), a.Hours, rules.NoticeHours),
			"hand_to_staff", map[string]any{"reason": tr("change to ", "cambio en la cita ") + id + tr(" without enough notice", " sin suficiente antelación")})
	}
	cancel := func(thought string) Decision {
		return call(thought, "cancel_appointment", map[string]any{"appointment_id": id})
	}

	if date == "" {
		if done("cancel_appointment") {
			return reply(tr("It is cancelled.", "Está cancelada."), tr("Your appointment is cancelled. We hope to see you soon.", "Tu cita está cancelada. Esperamos verte pronto."))
		}
		return cancel(fmt.Sprintf(tr("It starts in %d hours. Cancelling.", "Empieza en %d horas. La cancelo."), a.Hours))
	}

	moved := reply(tr("Both steps are done.", "Los dos pasos están hechos."), fmt.Sprintf(tr("Your appointment is now on %s at %s.", "Tu cita queda para el %s a las %s."), date, hour))
	if !rules.SafeMove && !done("cancel_appointment") {
		return cancel(tr("To move it, I cancel the old appointment first and then book the new time.", "Para moverla, primero cancelo la cita anterior y luego reservo la nueva hora."))
	}
	if !done("find_slots") {
		return findSlots()
	}
	ok, times := free()
	switch {
	case !ok && done("cancel_appointment"):
		return reply(tr("The new time is taken, and the old appointment is already cancelled.", "La nueva hora está ocupada y la cita anterior ya está cancelada."), tr("Sorry, that time is taken and your old appointment was cancelled. ", "Lo siento, esa hora está ocupada y tu cita anterior se canceló. ")+times)
	case !ok:
		return reply(tr("The new time is taken. The old appointment stays.", "La nueva hora está ocupada. La cita anterior se queda."), tr("Sorry, that time is taken, so I kept your appointment. ", "Lo siento, esa hora está ocupada, así que mantuve tu cita. ")+times)
	case !done("book_appointment"):
		return book(tr("The new time is free. Booking.", "La nueva hora está libre. Reservo."))
	case !done("cancel_appointment"):
		return cancel(tr("The new time is booked, so I can cancel the old one.", "La nueva hora está reservada, así que ya puedo cancelar la anterior."))
	}
	return moved
}
