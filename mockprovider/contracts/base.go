// Package contracts holds the mock provider's wire shapes (api/mockprovider-api.yaml) and the
// BaseResponse envelope every response goes through.
package contracts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Err is the error part of the envelope.
type Err struct {
	Message string `json:"message"`
}

// BaseResponse is the envelope every mock provider HTTP response uses.
type BaseResponse struct {
	Success bool        `json:"success"`
	Error   *Err        `json:"error,omitempty"`
	Data    interface{} `json:"data,omitempty"`
}

// MaxRequestBodyBytes caps every request body at 64 KiB. A larger body is never read in full.
const MaxRequestBodyBytes = 64 << 10

// errInvalidBody is the one decode failure every caller sees.
var errInvalidBody = errors.New("invalid request body")

// UnmarshalRequest decodes the JSON request body strictly into destination: a body over
// MaxRequestBodyBytes, an unknown field, a value of the wrong type, a non-object or trailing
// data all fail with "invalid request body".
func UnmarshalRequest(r *http.Request, destination interface{}) error {
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, MaxRequestBodyBytes))
	if err != nil {
		return errInvalidBody
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return errInvalidBody
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errInvalidBody
	}
	return nil
}

// SuccessResponse writes a success envelope with the HTTP status mapped from a SUCCESS_* constant.
// An unknown constant falls back to 200.
func SuccessResponse(rw http.ResponseWriter, responseData interface{}, status string) {
	httpStatus, ok := successStatuses[status]
	if !ok {
		httpStatus = http.StatusOK
	}
	writeJSON(rw, httpStatus, BaseResponse{Success: true, Data: responseData})
}

// ErrorResponse writes an error envelope with the HTTP status mapped from an ERROR_* constant.
// An unknown constant falls back to 500.
func ErrorResponse(rw http.ResponseWriter, er error, status string) {
	httpStatus, ok := errorStatuses[status]
	if !ok {
		httpStatus = http.StatusInternalServerError
	}
	writeJSON(rw, httpStatus, BaseResponse{Success: false, Error: &Err{Message: er.Error()}})
}

func writeJSON(rw http.ResponseWriter, httpStatus int, response interface{}) {
	responseJSON, _ := json.Marshal(response)
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(httpStatus)
	_, _ = rw.Write(responseJSON)
}
