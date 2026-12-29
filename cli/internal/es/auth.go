package es

import (
	"encoding/base64"
	"net/http"
	"strings"
)

type Auth struct {
	Type         string
	Username     string
	Password     string
	APIKey       string
	AccessKey    string
	SecretKey    string
	SessionToken string
	Region       string
	Service      string
}

const (
	AuthNone   = "none"
	AuthBasic  = "basic"
	AuthAPIKey = "api_key"
	AuthAWS    = "aws_iam"
)

func (a Auth) Apply(req *http.Request, body []byte) error {
	switch strings.ToLower(a.Type) {
	case "", AuthNone:
		return nil
	case AuthBasic:
		req.SetBasicAuth(a.Username, a.Password)
		return nil
	case AuthAPIKey:
		key := strings.TrimSpace(a.APIKey)
		if key == "" {
			return Configf("api key authentication requires an api key")
		}
		if !strings.Contains(key, ":") && !looksBase64(key) {
			key = base64.StdEncoding.EncodeToString([]byte(key))
		} else if strings.Contains(key, ":") {
			key = base64.StdEncoding.EncodeToString([]byte(key))
		}
		req.Header.Set("Authorization", "ApiKey "+key)
		return nil
	case AuthAWS:
		signer := Signer{
			AccessKey:    a.AccessKey,
			SecretKey:    a.SecretKey,
			SessionToken: a.SessionToken,
			Region:       a.Region,
			Service:      a.Service,
		}
		return signer.Sign(req, body)
	default:
		return Configf("unknown auth type %q", a.Type)
	}
}

func looksBase64(value string) bool {
	if len(value) < 8 {
		return false
	}
	_, err := base64.StdEncoding.DecodeString(value)
	return err == nil
}

func (a Auth) IsAWS() bool {
	return strings.EqualFold(a.Type, AuthAWS)
}
