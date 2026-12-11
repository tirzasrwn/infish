package infisical

import (
	"encoding/json"
	"io"
)

// AuditLine is one JSON line written to stderr per API command. It deliberately
// carries no credentials, headers or secret values.
type AuditLine struct {
	Cmd     string `json:"cmd"`
	Service string `json:"service,omitempty"`
	Project string `json:"project,omitempty"`
	Env     string `json:"env,omitempty"`
	Path    string `json:"path,omitempty"`
	Status  int    `json:"status"`
	MS      int64  `json:"ms"`
}

func WriteAudit(w io.Writer, line AuditLine) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(line)
}
