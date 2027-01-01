package types

// DeskMethod is a kernel-stamped immutable revision. Previous is the CAS
// basis. The grants bound delegation when invoked, never the author's rights.
type DeskMethod struct {
	Author   string   `json:"author"`
	RunID    string   `json:"run_id"`
	Name     string   `json:"name"`
	Digest   string   `json:"digest"`
	Previous string   `json:"previous,omitempty"`
	Prompt   string   `json:"prompt,omitempty"`
	Exact    string   `json:"exact,omitempty"`
	Grants   []string `json:"grants,omitempty"`
	Labels   []string `json:"labels,omitempty"`
}

func (m DeskMethod) Ref() string { return "method:" + m.Author + "@" + m.Digest + "#" + m.Name }
