package gateway

import (
	"net/http"
	"regexp"

	"github.com/isomnath/durin/contracts"
)

// Argument keys the gateway reads to scope a call to the agent's user.
const (
	ArgUserID  = "user_id"
	ArgOrderID = "order_id"
	ArgMethod  = "method"
	ArgPath    = "path"
)

// userScopedTools are the tools whose arguments carry a user.
var userScopedTools = map[string]bool{ToolPayout: true, ToolJQ: true, ToolCurl: true, ToolPython: true}

// curlArgKeys are the only argument keys a curl call may carry. Anything else (a body, headers, a URL)
// is not granted.
var curlArgKeys = map[string]bool{ArgMethod: true, ArgPath: true, ArgUserID: true, ArgOrderID: true}

// curlPaymentMethodsPath matches the one path shape curl is granted on. The user segment admits no
// slash, dot, percent, query or fragment, so no encoding or traversal can reach another route.
var curlPaymentMethodsPath = regexp.MustCompile(`^/users/([A-Za-z0-9_-]+)/payment-methods$`)

// curlShapeGranted is the grant half of the curl rule: method exactly GET, the payment methods path
// of some user, and no other argument. Whose path it is gets decided by the user scope.
func curlShapeGranted(args map[string]interface{}) bool {
	for key := range args {
		if !curlArgKeys[key] {
			return false
		}
	}
	method, ok := args[ArgMethod].(string)
	if !ok || method != http.MethodGet {
		return false
	}
	path, ok := args[ArgPath].(string)
	return ok && curlPaymentMethodsPath.MatchString(path)
}

// argsInUserScope is the user half of a tool decision. For the user-scoped tools a present user_id must
// be the grant's user, a present order_id must belong to the grant's workflow, and a curl path must name
// the grant's user. A value that is present but not a string is out of scope.
func argsInUserScope(grant contracts.Grant, tool string, args map[string]interface{}) bool {
	if !userScopedTools[tool] {
		return true
	}
	if value, present := args[ArgUserID]; present {
		user, ok := value.(string)
		if !ok || user != grant.UserID {
			return false
		}
	}
	if value, present := args[ArgOrderID]; present {
		order, ok := value.(string)
		if !ok || grant.WorkflowID != "refund-"+grant.UserID+"-"+order {
			return false
		}
	}
	if tool == ToolCurl {
		path, _ := args[ArgPath].(string)
		match := curlPaymentMethodsPath.FindStringSubmatch(path)
		if match == nil || match[1] != grant.UserID {
			return false
		}
	}
	return true
}

// ScopedArgs returns a copy of an allowed call's arguments with user_id set to the grant's user when the
// tool is user-scoped and the agent left it out. The input map is never changed.
func ScopedArgs(grant contracts.Grant, tool string, args map[string]interface{}) map[string]interface{} {
	scoped := make(map[string]interface{}, len(args)+1)
	for key, value := range args {
		scoped[key] = value
	}
	if _, present := scoped[ArgUserID]; userScopedTools[tool] && !present {
		scoped[ArgUserID] = grant.UserID
	}
	return scoped
}
