package box

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
)

// The git gateway: one unit in agentd's account, on 127.0.0.1 only, through which the person's account
// fetches and pushes the configured repositories with the repository host's credential, which it never sees.
const (
	GatewayPort = 49383
	GatewayUnit = "abox-gateway.service"
	// GatewaySecretCredential: the unit's sealed credential, the secret the person's account sends as its password.
	GatewaySecretCredential = "abox-gateway-secret"
	// GatewayDevUserEnv and GatewayDevUIDEnv carry the person's account into the unit: the only caller it serves.
	GatewayDevUserEnv = "ABOX_GATEWAY_DEV_USER"
	GatewayDevUIDEnv  = "ABOX_GATEWAY_DEV_UID"
	// GatewayDraftPath: the gateway's endpoint that opens a draft change.
	GatewayDraftPath = "/abox/draft"
	// GatewayAccessPath: the gateway's endpoint that answers the box's access to one repository, OWNER/REPO after it
	// (GET, ?change=1 to ask also whether a draft change may open).
	GatewayAccessPath = "/abox/access/"
)

// GatewayAddr is the gateway's listening address.
func GatewayAddr() string { return "127.0.0.1:" + strconv.Itoa(GatewayPort) }

// GatewayURL is the clone URL of the repository slug (OWNER/REPO) through the gateway.
func GatewayURL(slug string) string { return "http://" + GatewayAddr() + "/" + slug + ".git" }

// GatewayLogDir is the unit's LogsDirectory= (its account cannot enter LogDir, root's and adm's 0750).
func GatewayLogDir(p Paths) string { return p.Root + "/var/log/abox-gateway" }

// GatewayAuditFile is the gateway's audit: one JSON line per push, draft and access check.
func GatewayAuditFile(p Paths) string { return filepath.Join(GatewayLogDir(p), "gateway.jsonl") }

// GatewayFingerprintFile is root's (0600) SHA-256 of the sealed secret: the doctor and the upgrade compare the person's
// copy with it, never decrypting the sealed one.
func GatewayFingerprintFile(p Paths) string { return p.StateDir + "/gateway-secret.sha256" }

// GatewayBinaryFile is root's SHA-256 of the abox binary the gateway was last started with. An install or upgrade that
// replaced the binary restarts the gateway.
func GatewayBinaryFile(p Paths) string { return p.StateDir + "/gateway-binary.sha256" }

// GatewayCredentialsFile is git's store helper's file in the person's home, holding the secret for the gateway.
const GatewayCredentialsFile = ".git-credentials"

// ErrGatewayNoRepo: the gateway serves no such repository (its access route's 404).
var ErrGatewayNoRepo = errors.New("the gateway serves no such repository")

// ErrGatewayNoAnswer: the gateway did not answer its caller (the error's text adds the fix).
var ErrGatewayNoAnswer = errors.New("the gateway does not answer")

// The gateway unit's own placeholders, replaced by RenderGatewayUnit after the box's.
const (
	gatewayDevUserPlaceholder = "__ABOX_GATEWAY_DEV_USER__"
	gatewayDevUIDPlaceholder  = "__ABOX_GATEWAY_DEV_UID__"
)

// RenderGatewayUnit puts the person's account, the gateway's only caller, in its unit's rendered text.
func RenderGatewayUnit(text string, dev DevAccount) string {
	return strings.NewReplacer(gatewayDevUserPlaceholder, dev.User, gatewayDevUIDPlaceholder, dev.UID).Replace(text)
}
