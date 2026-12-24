package gateway

import (
	"fmt"

	"github.com/isomnath/durin/contracts"
)

// HeaderAPIKey is the mock provider's key header.
const HeaderAPIKey = contracts.HeaderAPIKey

// credentialSource names the header a tool's request carries and the SecretStore key that fills it.
type credentialSource struct {
	header    string
	secretKey string
}

// credentialTable is the injection table. Only payout and curl get a credential. Every other tool
// gets none, and nothing outside this table is ever read from the SecretStore for a tool call.
var credentialTable = map[string]credentialSource{
	ToolPayout: {header: HeaderAPIKey, secretKey: contracts.SecretMockProviderAPIKey},
	ToolCurl:   {header: HeaderAPIKey, secretKey: contracts.SecretMockProviderAPIKey},
}

// Injector adds a tool's credentials to an allowed ExecRequest. The executor and payout clients send them
// as headers. ExecRequest.Credentials is never marshalled.
type Injector struct {
	store SecretStore
}

// NewInjector builds the injector over the SecretStore.
func NewInjector(store SecretStore) *Injector {
	return &Injector{store: store}
}

// Inject returns a copy of req whose Credentials hold the tool's headers, empty for a tool with none.
// A secret that cannot be read is a fault, and the error names the key only.
func (injector *Injector) Inject(req contracts.ExecRequest) (contracts.ExecRequest, error) {
	req.Credentials = map[string]string{}
	source, ok := credentialTable[req.Tool]
	if !ok {
		return req, nil
	}
	value, err := injector.store.Get(source.secretKey)
	if err != nil {
		return contracts.ExecRequest{}, fmt.Errorf("gateway: credential %s for tool %s: %w", source.secretKey, req.Tool, err)
	}
	req.Credentials[source.header] = value
	return req, nil
}
