package inventoryrelay

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHubSignatureMatchesWebContractVector(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, Path, nil)
	request.Header.Set("Authorization", "Token relay-fixture")
	request.Header.Set("X-Agent-Identity", "identity-fixture")
	request.Header.Set(ClaimHeader, "0123456789abcdef0123456789abcdef")
	got := Proof("hub-fixture", request, Path, "1805716800", []byte(`{"page":2}`))
	if got != "2a291c76d255252027bc8e7c79a09d0dfb5cb0fa02f89008511aef3b1907e015" {
		t.Fatal("inventory HUB proof differs from the Web contract")
	}
}
