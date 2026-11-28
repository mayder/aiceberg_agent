package inventoryrelay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
)

const Path = "/v1/security-inventory"

const (
	ClaimHeader = "X-Agent-Inventory-Claim"
	TimeHeader  = "X-Aiceberg-Inventory-Hub-Time"
	ProofHeader = "X-Aiceberg-Inventory-Hub-Proof"
)

func Proof(secret string, request *http.Request, route, issued string, body []byte) string {
	canonical := fmt.Sprintf("agent.security-inventory.relay.v1\n%s\n%s\n%s\n%x\n%x\n%x\n%x\n%x",
		request.Method, route, issued,
		sha256.Sum256([]byte(request.URL.RawQuery)),
		sha256.Sum256([]byte(request.Header.Get("Authorization"))),
		sha256.Sum256([]byte(request.Header.Get("X-Agent-Identity"))),
		sha256.Sum256([]byte(request.Header.Get(ClaimHeader))),
		sha256.Sum256(body))
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}
