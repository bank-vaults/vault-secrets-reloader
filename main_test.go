// Copyright © 2026 Bank-Vaults Maintainers
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestControllerMode(t *testing.T) {
	require.Equal(t, "annotation", defaultMode)
	require.NoError(t, validateMode("annotation"))
	require.ErrorContains(t, validateMode(""), "unknown mode")
	require.ErrorContains(t, validateMode("typo"), "unknown mode")
}

func TestChartMode(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is required for chart tests")
	}

	render := func(args ...string) (string, error) {
		cmd := append([]string{"template", "test", "deploy/charts/vault-secrets-reloader"}, args...)
		out, err := exec.Command("helm", cmd...).CombinedOutput()
		return string(out), err
	}

	defaults, err := render()
	require.NoError(t, err, defaults)
	require.NotContains(t, defaults, "-mode")

	// A null override removes the key, as in releases installed before mode existed.
	for _, mode := range []string{"annotation", "null"} {
		output, err := render("--set", "mode="+mode)
		require.NoError(t, err, output)
		require.Equal(t, defaults, output, "mode=%s", mode)
	}

	for _, mode := range []string{"typo", ""} {
		output, err := render("--set-string", "mode="+mode)
		require.Error(t, err, "mode %q", mode)
		require.Contains(t, output, "mode")
		require.Contains(t, output, "annotation")
	}
}
