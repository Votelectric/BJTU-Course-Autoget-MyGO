//go:build !linux

package main

import "net/http"

func schoolTransport() http.RoundTripper { return nil }
