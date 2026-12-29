// SPDX-License-Identifier: Apache-2.0

package ai

import "testing"

func TestAddress(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		model Model
		want  string
	}{
		{Model{Provider: Claude, Endpoint: "https://api.anthropic.com"}, "https://api.anthropic.com/v1"},
		{Model{Provider: Claude, Endpoint: "https://api.anthropic.com/"}, "https://api.anthropic.com/v1"},
		{Model{Provider: Claude, Endpoint: "https://api.anthropic.com/v1"}, "https://api.anthropic.com/v1"},
		{Model{Provider: Claude, Endpoint: "https://example.org/custom/v1/"}, "https://example.org/custom/v1"},
		{Model{Provider: OpenAI, Endpoint: "https://example.org"}, "https://example.org"},
	} {
		if got := address(c.model); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.model.Provider, c.model.Endpoint, got, c.want)
		}
	}
}
