// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package integration

import (
	"io"
	"net/http"

	"github.com/aeciopires/seetok/internal/catalog"
)

func struct2filter() catalog.Filter { return catalog.Filter{} }

func httpGet(t interface{ Fatal(...any) }, url string) (int, string) {
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("X-Seetok-Token", "tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}
