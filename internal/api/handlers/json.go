package handlers

import (
	"encoding/json"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// WantsJSON reports whether a client explicitly asks for JSON. A wildcard
// alone retains the browser/HTMX representation. Prefer HTML on equal weights
// when both formats are explicitly listed.
func WantsJSON(r *http.Request) bool {
	var jsonQuality, htmlQuality float64
	for _, line := range r.Header.Values("Accept") {
		for _, entry := range strings.Split(line, ",") {
			kind, params, err := mime.ParseMediaType(strings.TrimSpace(entry))
			if err != nil {
				continue
			}
			q := 1.0
			if weight, ok := params["q"]; ok {
				q, err = strconv.ParseFloat(weight, 64)
				if err != nil || !(q >= 0 && q <= 1) {
					continue
				}
			}
			switch kind {
			case "application/json":
				jsonQuality = max(jsonQuality, q)
			case "text/html":
				htmlQuality = max(htmlQuality, q)
			}
		}
	}
	return jsonQuality > htmlQuality
}

type errorResponse struct {
	Error string `json:"error"`
}

type messageResponse struct {
	Message string `json:"message"`
}

func sendResponse(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func sendError(w http.ResponseWriter, r *http.Request, message string, status int) {
	if WantsJSON(r) {
		sendResponse(w, status, errorResponse{message})
		return
	}
	http.Error(w, message, status)
}

func varyAccept(w http.ResponseWriter) {
	w.Header().Add("Vary", "Accept")
}
