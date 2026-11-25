package message

// MapText applies fn to every free-text field of m in place. It is used for secret redaction,
// so it must cover exactly the fields listed in freeText (kept next to each other on purpose).
func MapText(m *Message, fn func(string) string) {
	m.Subject, m.Body = fn(m.Subject), fn(m.Body)
	for i := range m.Refs {
		m.Refs[i].Value = fn(m.Refs[i].Value)
	}
	for i := range m.Surfaces {
		m.Surfaces[i].Key = fn(m.Surfaces[i].Key)
	}
	for i := range m.Snippets {
		m.Snippets[i].Text = fn(m.Snippets[i].Text)
	}
	for i := range m.Design {
		m.Design[i].Choice, m.Design[i].Rationale = fn(m.Design[i].Choice), fn(m.Design[i].Rationale)
		for j := range m.Design[i].Governs {
			m.Design[i].Governs[j] = fn(m.Design[i].Governs[j])
		}
	}
	if m.Intent != nil {
		m.Intent.Task, m.Intent.Summary = fn(m.Intent.Task), fn(m.Intent.Summary)
	}
	if m.Proposal != nil {
		m.Proposal.Question = fn(m.Proposal.Question)
		for i := range m.Proposal.Options {
			m.Proposal.Options[i].Label, m.Proposal.Options[i].Detail = fn(m.Proposal.Options[i].Label), fn(m.Proposal.Options[i].Detail)
		}
	}
	if m.Position != nil {
		for i := range m.Position.Arguments {
			m.Position.Arguments[i].Claim = fn(m.Position.Arguments[i].Claim)
			for j := range m.Position.Arguments[i].Refs {
				m.Position.Arguments[i].Refs[j] = fn(m.Position.Arguments[i].Refs[j])
			}
		}
		for i := range m.Position.Concessions {
			m.Position.Concessions[i] = fn(m.Position.Concessions[i])
		}
		for i := range m.Position.Asks {
			m.Position.Asks[i] = fn(m.Position.Asks[i])
		}
	}
	if m.Decision != nil {
		m.Decision.Note = fn(m.Decision.Note)
	}
}

// TrustName renders a trust level.
func TrustName(l int) string {
	switch l {
	case TrustObserve:
		return "observe"
	case TrustConverse:
		return "converse"
	case TrustNegotiate:
		return "negotiate"
	}
	return "blocked"
}

// ParseTrust parses a level name or digit.
func ParseTrust(s string) (int, bool) {
	switch s {
	case "blocked", "0":
		return TrustBlocked, true
	case "observe", "1":
		return TrustObserve, true
	case "converse", "2":
		return TrustConverse, true
	case "negotiate", "3":
		return TrustNegotiate, true
	}
	return 0, false
}
