package contracts

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/isomnath/durin/log"
)

// Err is the error part of the envelope. The spec requires message, so it is never omitted.
type Err struct {
	Message string `json:"message"`
}

// BaseResponse is the envelope every Durin HTTP response uses.
type BaseResponse struct {
	Success bool        `json:"success"`
	Error   *Err        `json:"error,omitempty"`
	Data    interface{} `json:"data,omitempty"`
}

// MaxRequestBodyBytes caps every request body on the API and gateway listeners at 1 MiB. A full agent
// history under a 90000-token budget is about 360 KiB, well below it. A larger body is never read in full.
const MaxRequestBodyBytes = 1 << 20

// ReadRequestBody reads the request body, at most MaxRequestBodyBytes, with a standard error. A body over
// the cap fails with the same error as an unreadable one, so callers answer with their invalid body 400.
func ReadRequestBody(r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, MaxRequestBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			log.Log.HTTPErrorf(r, "request body over the %d byte cap", MaxRequestBodyBytes)
		} else {
			log.Log.HTTPErrorf(r, "failed to read request body with error: %v", err)
		}
		return nil, errors.New("failed to read request body")
	}
	return body, nil
}

// UnmarshalRequest decodes the JSON request body into destination with a standard error.
func UnmarshalRequest(r *http.Request, destination interface{}) error {
	body, err := ReadRequestBody(r)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, destination); err != nil {
		log.Log.HTTPErrorf(r, "failed to deserialize json request body with error: %v", err)
		return errors.New("failed to deserialize json request body to destination interface")
	}
	return nil
}

// SuccessResponse writes a success envelope with the HTTP status mapped from a SUCCESS_* constant.
// An unknown constant falls back to 200. Nil collections in responseData go on the wire as [] and {},
// in this one place. A nil responseData is still left out.
func SuccessResponse(rw http.ResponseWriter, responseData interface{}, status string) {
	httpStatus, ok := successStatuses[status]
	if !ok {
		httpStatus = http.StatusOK
	}
	writeJSON(rw, httpStatus, BaseResponse{Success: true, Data: normalizeCollections(responseData)})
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
