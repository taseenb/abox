package box

// The catalog of the services abox knows for repository secrets, in the binary so the client needs no box.

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

//go:embed secrets-catalog.json
var secretsCatalog []byte

type SecretService struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Hosts  []string `json:"hosts"`
	Header string   `json:"header"`
	Names  []string `json:"names"`
	Plain  []string `json:"plain,omitempty"`
	Prefix string   `json:"prefix,omitempty"`
}

var (
	catalogOnce     sync.Once
	catalogServices []SecretService
	catalogErr      error
)

func SecretServices() []SecretService {
	catalogOnce.Do(func() {
		var c struct {
			Services []SecretService `json:"services"`
		}
		if catalogErr = json.Unmarshal(secretsCatalog, &c); catalogErr == nil {
			catalogServices = c.Services
		}
	})
	if catalogErr != nil {
		panic(fmt.Sprintf("the embedded secrets catalog is invalid: %v", catalogErr))
	}
	return catalogServices
}

func SecretServiceFor(name string) (SecretService, bool) {
	for _, s := range SecretServices() {
		for _, n := range s.Names {
			if n == name {
				return s, true
			}
		}
	}
	return SecretService{}, false
}

func PlainServiceFor(name string) (SecretService, bool) {
	for _, s := range SecretServices() {
		for _, n := range s.Plain {
			if n == name {
				return s, true
			}
		}
	}
	return SecretService{}, false
}

// credentialHeaders: the headers a secret's value goes into; never one a host may echo back.
var credentialHeaders = []string{"Authorization", "X-Api-Key", "Api-Key", "Apikey", "X-Auth-Token", "X-Access-Token",
	"X-Api-Token", "Private-Token"}

func CredentialHeader(name string) bool {
	for _, h := range credentialHeaders {
		if strings.EqualFold(h, name) {
			return true
		}
	}
	for _, svc := range SecretServices() {
		header, _, _ := strings.Cut(svc.Header, ":")
		if strings.EqualFold(strings.TrimSpace(header), name) {
			return true
		}
	}
	return false
}
