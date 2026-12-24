// Package secrets is the file adapter behind the gateway's SecretStore interface. It reads
// the flat secrets.yaml once at boot. No value is ever logged or put into an error message.
package secrets

import (
	"fmt"
	"os"

	"go.yaml.in/yaml/v3"
)

// FileStore holds the values of one flat YAML secrets file in memory.
type FileStore struct {
	values map[string]string
}

// NewFileStore reads the secrets file at path (GATEWAY_SECRETS_FILE). The parse error is not wrapped,
// because a YAML error can quote the offending value.
func NewFileStore(path string) (*FileStore, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("secrets: read %s: %w", path, err)
	}
	values := map[string]string{}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("secrets: %s is not a flat YAML map of string values", path)
	}
	return &FileStore{values: values}, nil
}

// Get returns the value of one key. A missing or empty key is an error that names the key only.
func (store *FileStore) Get(key string) (string, error) {
	value, ok := store.values[key]
	if !ok || value == "" {
		return "", fmt.Errorf("secrets: key %s is not set", key)
	}
	return value, nil
}
