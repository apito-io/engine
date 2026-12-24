package services

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCustomResponseWriterFlushesForStreaming(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &CustomResponseWriter{ResponseWriter: rec, Body: new(bytes.Buffer)}
	_, _ = w.Write([]byte("data: {}\n\n"))
	if err := http.NewResponseController(w).Flush(); err != nil {
		t.Fatalf("flush through the auth writer: %v", err)
	}
	if !rec.Flushed {
		t.Fatal("the underlying writer was not flushed")
	}
	if w.Unwrap() != rec {
		t.Fatal("Unwrap must return the wrapped writer")
	}
}
