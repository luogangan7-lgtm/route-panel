package domain

type Format string
type Behavior string

const (
	YAML      Format   = "yaml"
	Text      Format   = "text"
	MRS       Format   = "mrs"
	Domain    Behavior = "domain"
	IPCIDR    Behavior = "ipcidr"
	Classical Behavior = "classical"
)

// Supports checks the declared pair only. Artifact bytes must be validated separately.
func (f Format) Supports(b Behavior) bool {
	switch f {
	case YAML, Text:
		return b == Domain || b == IPCIDR || b == Classical
	case MRS:
		return b == Domain || b == IPCIDR
	}
	return false
}
