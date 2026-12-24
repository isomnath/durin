package contracts

// PingResponse is the /ping payload on every listener.
type PingResponse struct {
	Message string `json:"message"`
}
