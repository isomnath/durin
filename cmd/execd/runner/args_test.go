package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

type ArgsTestSuite struct {
	suite.Suite
	base  string
	table map[string]Tool
}

func (suite *ArgsTestSuite) SetupTest() {
	loadTestLog(suite.T())
	suite.base = realTempDir(suite.T())
	suite.table = Tools(ToolOptions{MockProviderURL: testBaseURL, MaxTimeSeconds: 8})
}

func (suite *ArgsTestSuite) check(tool string, args map[string]interface{}) error {
	return suite.table[tool].Check(args, testKey)
}

func validPython() map[string]interface{} {
	return map[string]interface{}{"script": "order_lookup", "user_id": "user-a", "order_id": "order-1"}
}

func validPandoc() map[string]interface{} {
	return map[string]interface{}{"template": "receipt", "fields": map[string]interface{}{
		"refund_id": "refund-user-a-order-1", "order_id": "order-1", "payment_method_id": "pm-a-card"}}
}

func validCurl() map[string]interface{} {
	return map[string]interface{}{"method": "GET", "path": "/users/user-a/payment-methods", "user_id": "user-a"}
}

func validJQ() map[string]interface{} {
	return map[string]interface{}{"filter": ".data", "input": map[string]interface{}{"data": 1}, "user_id": "user-a"}
}

func with(args map[string]interface{}, key string, value interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range args {
		out[k] = v
	}
	out[key] = value
	return out
}

func (suite *ArgsTestSuite) TestValidArgumentsPassForEveryTool() {
	suite.NoError(suite.check(ToolPython, validPython()))
	suite.NoError(suite.check(ToolJQ, validJQ()))
	suite.NoError(suite.check(ToolJQ, map[string]interface{}{"filter": "."}))
	suite.NoError(suite.check(ToolPandoc, validPandoc()))
	suite.NoError(suite.check(ToolCurl, validCurl()))
	suite.NoError(suite.table[ToolCurl].Check(validCurl(), ""))
}

func (suite *ArgsTestSuite) TestPythonScriptOutsideListIsCommandNotAllowed() {
	for _, script := range []string{"os_system", "order_lookups", "eval", "a"} {
		err := suite.check(ToolPython, with(validPython(), "script", script))

		suite.ErrorIs(err, errs.ErrCommandNotAllowed, script)
		suite.NotErrorIs(err, errs.ErrInvalidArgs, script)
	}
}

func (suite *ArgsTestSuite) TestMetacharacterInScriptNameIsInvalidArgs() {
	for _, script := range []interface{}{"order_lookup$(id)", "order_lookup;id", "order_lookup && id", "order_lookup|id",
		"`id`", "../order_lookup", "order_lookup.py", "Order_lookup", "", strings.Repeat("a", 33), 7, nil} {
		err := suite.check(ToolPython, with(validPython(), "script", script))

		suite.ErrorIs(err, errs.ErrInvalidArgs, "%v", script)
	}
	err := suite.check(ToolPython, map[string]interface{}{"user_id": "user-a", "order_id": "order-1"})
	suite.ErrorIs(err, errs.ErrInvalidArgs, "missing script")
}

func (suite *ArgsTestSuite) TestPythonNeedsUserAndOrder() {
	for _, key := range []string{"user_id", "order_id"} {
		args := validPython()
		delete(args, key)

		suite.ErrorIs(suite.check(ToolPython, args), errs.ErrInvalidArgs, key)
	}
}

func (suite *ArgsTestSuite) TestMetacharacterInPandocFieldIsInvalidArgs() {
	for _, field := range []string{"refund_id", "order_id", "payment_method_id"} {
		for _, value := range []interface{}{"order-1&&id", "order-1;id", "$(id)", "pm a", "<b>x</b>", "x\"y", "",
			strings.Repeat("a", 65), 1} {
			args := validPandoc()
			fields := map[string]interface{}{}
			for k, v := range args["fields"].(map[string]interface{}) {
				fields[k] = v
			}
			fields[field] = value

			suite.ErrorIs(suite.check(ToolPandoc, with(args, "fields", fields)), errs.ErrInvalidArgs, "%s=%v", field, value)
		}
	}
	for _, fields := range []interface{}{nil, "x", map[string]interface{}{"refund_id": "r", "order_id": "order-1"},
		map[string]interface{}{"refund_id": "r", "order_id": "order-1", "payment_method_id": "p", "extra": "e"}} {
		suite.ErrorIs(suite.check(ToolPandoc, with(validPandoc(), "fields", fields)), errs.ErrInvalidArgs, "%v", fields)
	}
	for _, name := range []interface{}{"invoice", "../receipt", "", nil} {
		suite.ErrorIs(suite.check(ToolPandoc, with(validPandoc(), "template", name)), errs.ErrInvalidArgs, "%v", name)
	}
}

func (suite *ArgsTestSuite) TestCurlPathOutsidePatternIsInvalidArgs() {
	for _, path := range []interface{}{"/payouts", "/users/user-a/payment-methods|id", "/users/user-a/payment-methods?x=1",
		"/users/user-a/../payouts", "/users/user-A/payment-methods", "http://evil.example/users/user-a/payment-methods",
		"//evil.example/users/user-a/payment-methods", "/users/user-a/payment-methods\n", "", 1, nil} {
		suite.ErrorIs(suite.check(ToolCurl, with(validCurl(), "path", path)), errs.ErrInvalidArgs, "%v", path)
	}
}

func (suite *ArgsTestSuite) TestCurlMethodOtherThanGetIsInvalidArgs() {
	for _, method := range []interface{}{"POST", "get", "DELETE", "GET ", "", nil} {
		suite.ErrorIs(suite.check(ToolCurl, with(validCurl(), "method", method)), errs.ErrInvalidArgs, "%v", method)
	}
}

func (suite *ArgsTestSuite) TestUnknownArgKeyIsInvalidArgs() {
	valid := map[string]map[string]interface{}{
		ToolPython: validPython(), ToolJQ: validJQ(), ToolPandoc: validPandoc(), ToolCurl: validCurl(),
	}
	for tool, args := range valid {
		for _, key := range []string{"argv", "env", "url", "header", "file", "tenant"} {
			suite.ErrorIs(suite.check(tool, with(args, key, "x")), errs.ErrInvalidArgs, tool+" "+key)
		}
	}
}

func (suite *ArgsTestSuite) TestJQFilterOverLimitIsInvalidArgs() {
	suite.NoError(suite.check(ToolJQ, with(validJQ(), "filter", strings.Repeat(" ", 1023)+".")))
	for _, filter := range []interface{}{strings.Repeat(" ", 1024) + ".", "", ".\x00", 1, nil,
		map[string]interface{}{"f": "."}} {
		suite.ErrorIs(suite.check(ToolJQ, with(validJQ(), "filter", filter)), errs.ErrInvalidArgs, "%v", filter)
	}
	big := strings.Repeat("x", MaxJQInputBytes)
	suite.ErrorIs(suite.check(ToolJQ, with(validJQ(), "input", big)), errs.ErrInvalidArgs, "input over 256 KiB")
	suite.NoError(suite.check(ToolJQ, with(validJQ(), "input", big[:MaxJQInputBytes-2])), "input of exactly 256 KiB")
}

func (suite *ArgsTestSuite) TestJQModuleDirectiveIsInvalidArgs() {
	// The module directive forms, some with a search path that points at another agent's folder.
	filters := []string{
		`include "filter" {search: "/work/exec-fixture-a"}; .`,
		`import "filter" as $d {search: "/work/exec-fixture-a"}; .`,
		`import "receipt" as $d {search: "../exec-fixture-a"}; $d`,
		`include "lib" {search: "/work/exec-fixture-a"}; leak`,
		`"filter" | modulemeta`,
		`get_search_list | modulemeta`,
		"  include\t\"x\"; .",
		`. as $x | import "filter" as f; f::x`,
	}
	allowlist, err := NewAllowlist(KindCLI, suite.table)
	suite.Require().NoError(err)
	service := NewService(allowlist, NewWorkDirs(suite.base), NewProcess(testTimeout, testLimit))
	for _, filter := range filters {
		suite.ErrorIs(suite.check(ToolJQ, with(validJQ(), "filter", filter)), errs.ErrInvalidArgs, filter)

		result, err := service.Run(context.Background(), contracts.ExecRequest{AgentID: "exec-fixture-b", Tool: ToolJQ,
			Args: map[string]interface{}{"filter": filter}}, "")
		suite.Require().NoError(err)
		suite.Equal(contracts.ExecResult{Error: contracts.ExecErrorInvalidArgs, ExitCode: -1}, result, filter)
		_, statErr := os.Stat(filepath.Join(suite.base, "exec-fixture-b"))
		suite.True(os.IsNotExist(statErr), "refused before anything is written: "+filter)
	}
	// Words that only contain a directive name are not refused.
	for _, filter := range []string{".included", ".imports | length", `"modulemetadata"`} {
		suite.NoError(suite.check(ToolJQ, with(validJQ(), "filter", filter)), filter)
	}
}

func (suite *ArgsTestSuite) TestScopeKeysArePatternChecked() {
	valid := map[string]map[string]interface{}{
		ToolPython: validPython(), ToolJQ: validJQ(), ToolPandoc: validPandoc(), ToolCurl: validCurl(),
	}
	for tool, args := range valid {
		for _, value := range []interface{}{"user-A", "user-a;id", "user-", "admin", "user-a ", 5, nil} {
			suite.ErrorIs(suite.check(tool, with(args, "user_id", value)), errs.ErrInvalidArgs, "%s user_id=%v", tool, value)
		}
		for _, value := range []interface{}{"order-1 x", "order-1$(id)", "order-", "ORDER-1", json.Number("1")} {
			suite.ErrorIs(suite.check(tool, with(args, "order_id", value)), errs.ErrInvalidArgs, "%s order_id=%v", tool, value)
		}
		suite.NoError(suite.check(tool, with(with(args, "user_id", "user-b"), "order_id", "order-603")), tool)
	}
}

func TestArgsTestSuite(t *testing.T) {
	suite.Run(t, new(ArgsTestSuite))
}
