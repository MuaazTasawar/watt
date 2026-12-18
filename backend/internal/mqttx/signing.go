package mqttx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// ErrBadSignature means the payload was not signed with the home's secret.
var ErrBadSignature = errors.New("invalid message signature")

// envelope wraps every edge<->cloud message. The signature covers the exact
// body bytes, so no JSON canonicalization is needed on either side.
type envelope struct {
	V    int             `json:"v"`
	Body json.RawMessage `json:"body"`
	Sig  string          `json:"sig"`
}

// Seal marshals body and signs it with HMAC-SHA256(secret).
func Seal(secret []byte, body any) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{V: 1, Body: raw, Sig: sign(secret, raw)})
}

// Open verifies payload against secret and returns the raw signed body.
func Open(secret, payload []byte) (json.RawMessage, error) {
	var env envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return nil, errors.New("malformed envelope")
	}
	if env.V != 1 {
		return nil, errors.New("unsupported envelope version")
	}
	want, err := hex.DecodeString(env.Sig)
	if err != nil {
		return nil, ErrBadSignature
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(env.Body)
	if !hmac.Equal(mac.Sum(nil), want) {
		return nil, ErrBadSignature
	}
	return env.Body, nil
}

func sign(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
