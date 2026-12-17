package main

import (
	"context"
	"net/http"
)

// Database can be independently opted in. Files are deliberately left with
// no inspector in this image and will reject an enabled flag at startup.
func bindDevelopmentCloudData(ctx context.Context, mux *http.ServeMux, c devCredentialConfig) error {
	return mountDevelopmentCloudData(ctx, mux, c, nil)
}
