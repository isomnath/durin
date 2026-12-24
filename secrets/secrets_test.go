package secrets

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/gateway"
)

var _ gateway.SecretStore = (*FileStore)(nil)

const canary = "canary-mockprovider-value-7f3a"

type SecretStoreTestSuite struct {
	suite.Suite
	dir   string
	store *FileStore
}

func (suite *SecretStoreTestSuite) SetupTest() {
	suite.dir = suite.T().TempDir()
	path := suite.write("store.yaml", "MOCKPROVIDER_API_KEY: \""+canary+"\"\nANTHROPIC_API_KEY: \"replace-me\"\nEMPTY: \"\"\n")
	store, err := NewFileStore(path)
	suite.Require().NoError(err)
	suite.store = store
}

func (suite *SecretStoreTestSuite) write(name, content string) string {
	path := filepath.Join(suite.dir, name)
	suite.Require().NoError(os.WriteFile(path, []byte(content), 0o600))
	return path
}

func (suite *SecretStoreTestSuite) TestGetReturnsValueFromFile() {
	value, err := suite.store.Get("MOCKPROVIDER_API_KEY")
	suite.NoError(err)
	suite.Equal(canary, value)
	value, err = suite.store.Get("ANTHROPIC_API_KEY")
	suite.NoError(err)
	suite.Equal("replace-me", value)
}

func (suite *SecretStoreTestSuite) TestGetFailsOnMissingKey() {
	value, err := suite.store.Get("NOT_THERE")
	suite.EqualError(err, "secrets: key NOT_THERE is not set")
	suite.Empty(value)
	value, err = suite.store.Get("EMPTY")
	suite.EqualError(err, "secrets: key EMPTY is not set")
	suite.Empty(value)
}

func (suite *SecretStoreTestSuite) TestNewFailsOnMissingFile() {
	_, err := NewFileStore(filepath.Join(suite.dir, "absent.yaml"))
	suite.Error(err)
}

func (suite *SecretStoreTestSuite) TestParseErrorNeverQuotesAValue() {
	path := suite.write("nested.yaml", "MOCKPROVIDER_API_KEY:\n  - \""+canary+"\"\n")
	_, err := NewFileStore(path)
	suite.Require().Error(err)
	suite.NotContains(err.Error(), canary)
	suite.Equal("secrets: "+path+" is not a flat YAML map of string values", err.Error())
}

func TestSecretStoreTestSuite(t *testing.T) {
	suite.Run(t, new(SecretStoreTestSuite))
}
