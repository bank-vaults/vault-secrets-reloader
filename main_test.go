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
	require.Equal(t, "legacy", defaultMode)
	require.NoError(t, validateMode("legacy"))
	require.ErrorContains(t, validateMode("namespaced"), "not available")
	require.ErrorContains(t, validateMode(""), "unknown mode")
	require.ErrorContains(t, validateMode("typo"), "unknown mode")
}

func TestLegacyChart(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is required for chart tests")
	}

	render := func(args ...string) (string, error) {
		cmd := append([]string{"template", "test", "deploy/charts/vault-secrets-reloader",
			"--set", "collectorSyncPeriod=15s,reloaderRunPeriod=45s,env.VAULT_ROLE=reloader",
			"--set", "serviceAccount.create=false,serviceAccount.name=existing",
		}, args...)
		out, err := exec.Command("helm", cmd...).CombinedOutput()
		return string(out), err
	}

	defaults, err := render()
	require.NoError(t, err, defaults)
	explicit, err := render("--set", "mode=legacy")
	require.NoError(t, err, explicit)
	require.Equal(t, defaults, explicit)
	require.Contains(t, defaults, "serviceAccountName: existing")
	require.Contains(t, defaults, "name: VAULT_ROLE")
	require.Contains(t, defaults, "- 15s")
	require.Contains(t, defaults, "- 45s")
	require.NotContains(t, defaults, "-mode")
	require.NotContains(t, defaults, "vaultreloaders")
	require.NotContains(t, defaults, "kind: CustomResourceDefinition")

	for _, mode := range []string{"namespaced", "typo", ""} {
		output, err := render("--set-string", "mode="+mode)
		require.Error(t, err, "mode %q", mode)
		require.Contains(t, output, "mode")
		require.Contains(t, output, "legacy")
	}
}
