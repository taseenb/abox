package box

// What the `repos add` wizard learns through the repo host: candidates, root names, detect files (DetectFileMax each).

const DetectFileMax = 256 << 10

type Candidate struct {
	Slug    string `json:"slug"`
	Base    string `json:"default_branch"`
	Private bool   `json:"private"`
	Managed bool   `json:"managed"`
}

type Inspection struct {
	Slug       string    `json:"slug"`
	Base       string    `json:"default_branch"`
	Visibility string    `json:"visibility"`
	Empty      bool      `json:"empty,omitempty"`
	Proposal   Proposal  `json:"proposal"`
	Files      RepoFiles `json:"-"`
}
