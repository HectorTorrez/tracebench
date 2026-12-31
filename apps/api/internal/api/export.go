package api

import (
	"errors"
	"log"
	"mime"
	"net/http"

	"tracebench/internal/otlp"
)

func handleExport(fn func(r *http.Request, protobuf bool) (otlp.Export, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxOTLP)
		ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		protobuf := ct == "application/x-protobuf"
		var export otlp.Export
		err := error(httpError{http.StatusUnsupportedMediaType, "send OTLP as application/x-protobuf or application/json"})
		if protobuf || ct == "application/json" {
			export, err = fn(r, protobuf)
		} else {
			ct = "application/json"
		}
		w.Header().Set("Content-Type", ct)
		if err == nil {
			_, _ = w.Write(export.Response(protobuf))
			return
		}
		var he httpError
		if !errors.As(err, &he) {
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			he = httpError{http.StatusServiceUnavailable, "the trace could not be saved, try again"}
		}
		w.WriteHeader(he.code)
		_, _ = w.Write(otlp.Failure(he.msg, protobuf))
	}
}
