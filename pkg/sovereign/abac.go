package sovereign

// Marking identifies an export-control or sovereignty classification tag.
type Marking string

const (
	MarkingPublic     Marking = "PUBLIC"
	MarkingCUI        Marking = "CUI//SP-EXPT"
	MarkingEUExport   Marking = "EU-DUAL-USE"
	MarkingITAR       Marking = "ITAR-USML"
	MarkingClassified Marking = "SECRET-ENCLAVE"
)

// Subject is an authenticated user or service requesting access.
type Subject struct {
	UserID      string   `json:"user_id"`
	Nationality string   `json:"nationality"` // ISO-3166 alpha-2, e.g. "DE"
	USPerson    bool     `json:"us_person"`
	EUPerson    bool     `json:"eu_person"`
	Clearance   int      `json:"clearance"` // 0=none, 1=CUI, 2=Secret
	Programs    []string `json:"programs,omitempty"`
}

// Resource is a protected project, component, or artifact.
type Resource struct {
	ID      string  `json:"id"`
	Marking Marking `json:"marking"`
	Program string  `json:"program,omitempty"`
}

// ABACDecision is the deterministic policy verdict.
type ABACDecision struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// EvaluateABAC enforces export-control and sovereignty rules. Unknown
// markings are denied.
func EvaluateABAC(sub Subject, res Resource) ABACDecision {
	switch res.Marking {
	case "", MarkingPublic:
		return ABACDecision{Allowed: true, Reason: "public resource"}
	case MarkingCUI:
		if sub.Clearance < 1 {
			return ABACDecision{Reason: "CUI clearance required"}
		}
		return ABACDecision{Allowed: true, Reason: "CUI authorized"}
	case MarkingEUExport:
		if !sub.EUPerson || sub.Clearance < 1 {
			return ABACDecision{Reason: "EU Dual-Use / BAFA sovereignty authorization required"}
		}
		return ABACDecision{Allowed: true, Reason: "EU Dual-Use authorized"}
	case MarkingITAR:
		if !sub.USPerson || sub.Clearance < 1 {
			return ABACDecision{Reason: "403 Export Control Denied: ITAR USML requires U.S. Person"}
		}
		return ABACDecision{Allowed: true, Reason: "ITAR USML authorized"}
	case MarkingClassified:
		if sub.Clearance < 2 {
			return ABACDecision{Reason: "403 Denied: Secret clearance required"}
		}
		if res.Program == "" {
			return ABACDecision{Allowed: true, Reason: "classified clearance authorized"}
		}
		for _, p := range sub.Programs {
			if p == res.Program {
				return ABACDecision{Allowed: true, Reason: "program compartment authorized"}
			}
		}
		return ABACDecision{Reason: "403 Denied: missing program compartment " + res.Program}
	default:
		return ABACDecision{Reason: "403 Denied: unrecognized marking"}
	}
}
