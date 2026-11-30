// Package findings holds the stable finding ID that gop sarif, gop summary
// and gop report --format json share.
//
// The ID contract: ID is the first IDLength hex characters of the SHA-256
// of the rule ID and the finding's location parts, NUL separated. The parts
// are, per rule:
//
//   - GOP001 (mutable ref) and GOP003 (advisory): the repo, the workflow
//     file and the uses: value;
//   - GOP004 (agent), GOP005 (bot self-merge) and GOP006 (agent memory): the
//     repo and the workflow file;
//   - GOP002 (default permission): the org node ID.
//
// So the ID changes when the rule, the repo, the workflow file or the uses:
// line changes (a renamed repo or moved workflow is a new finding). It does
// not change with the run time, the order of findings, the evidence age,
// the principals that reach it, its severity or the share of reach its fix
// removes. It has no salt: a guessable name can be confirmed by hashing it.
package findings

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// IDLength is the number of hex characters of a finding ID.
const IDLength = 16

// IDKey is the SARIF partialFingerprints key whose value is ID.
const IDKey = "gopFinding/v1"

// ID is the stable ID of a finding of rule at the given location parts.
func ID(rule string, parts ...string) string {
	return hex.EncodeToString(Digest(rule, parts...))[:IDLength]
}

// Digest is the full SHA-256 of the rule ID and the parts, NUL separated.
// The SARIF gopFixableEdge/v1 fingerprint is its hex form.
func Digest(rule string, parts ...string) []byte {
	sum := sha256.Sum256([]byte(strings.Join(append([]string{rule}, parts...), "\x00")))
	return sum[:]
}
