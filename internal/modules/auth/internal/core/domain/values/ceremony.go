package values

type CeremonyType int

const (
	CeremonyTypeRegistration CeremonyType = iota
	CeremonyTypeLogin
)

var mapCeremonyToText = map[CeremonyType]string{
	CeremonyTypeRegistration: "registration",
	CeremonyTypeLogin:        "login",
}

func (t CeremonyType) String() string {
	if text, ok := mapCeremonyToText[t]; ok {
		return text
	}

	return "unknown"
}
