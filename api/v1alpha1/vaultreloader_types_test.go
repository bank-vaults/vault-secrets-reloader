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

package v1alpha1

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestRolloutLimit(t *testing.T) {
	require.EqualValues(t, 5, WaitStrategy{}.RolloutLimit())
	require.EqualValues(t, 1, WaitStrategy{Type: "Sequential"}.RolloutLimit())
	limit := int32(3)
	require.Equal(t, limit, WaitStrategy{Type: "Parallel", MaxConcurrentRollouts: &limit}.RolloutLimit())
}

func TestVaultReloaderAPI(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("run make test-api to test the CRD with envtest")
	}
	env := &envtest.Environment{
		UseExistingCluster:    new(false),
		CRDDirectoryPaths:     []string{"../../config/crd/bases"},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	ctx := t.Context()
	for _, ns := range []string{"team-a", "team-b", "team-c"} {
		require.NoError(t, c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
	}

	t.Run("examples", func(t *testing.T) {
		for _, example := range []string{"minimal", "advanced", "suspended"} {
			data, err := os.ReadFile(filepath.Join("../../examples/namespaced", example+".yaml"))
			require.NoError(t, err)
			var obj unstructured.Unstructured
			require.NoError(t, yaml.Unmarshal(data, &obj))
			require.NoError(t, c.Create(ctx, &obj, client.DryRunAll, client.FieldValidation(metav1.FieldValidationStrict)), example)
			var got VaultReloader
			require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &got))
			effective := got.Spec.WithDefaults()
			if example != "minimal" {
				// The live schema and the Go defaults must agree.
				require.Equal(t, effective.Source, got.Spec.Source)
				require.Equal(t, effective.Strategy, got.Spec.Strategy)
			}
			require.Equal(t, example == "suspended", effective.Suspend)
			require.Equal(t, "VaultKVv2", effective.Source.Type)
			require.Equal(t, "WorkloadReferences", effective.Strategy.Match.Type)
			require.Equal(t, "PatchPodTemplate", effective.Strategy.Update.Type)
			require.Equal(t, "Parallel", effective.Strategy.Wait.Type)
			require.EqualValues(t, 5, effective.Strategy.Wait.RolloutLimit())
			require.Equal(t, &metav1.Duration{Duration: 10 * time.Minute}, effective.Strategy.Wait.Timeout)
			if example == "advanced" {
				require.Len(t, effective.Destinations, 3)
				require.Equal(t, "production", effective.Destinations[0].Selector.MatchLabels["environment"])
				require.Equal(t, &metav1.Duration{Duration: time.Minute}, effective.Source.PollInterval)
			} else {
				require.Nil(t, effective.Source.PollInterval)
				require.Equal(t, []Destination{{Kind: "ALL"}}, effective.Destinations)
			}
		}
	})

	// Submit raw objects so empty lists and explicit zero values reach the API server.
	for _, tc := range []struct {
		name, spec string
		valid      bool
	}{
		{"empty spec", "{}", true},
		{"all kinds", "destinations: [{kind: ALL}]", true},
		{"selector", "destinations: [{kind: ALL, selector: {matchExpressions: [{key: team, operator: Exists}]}}]", true},
		{"sequential", "strategy: {wait: {type: Sequential}}", true},
		{"sequential limit", "strategy: {wait: {type: Sequential, maxConcurrentRollouts: 1}}", true},
		{"lowercase all", "destinations: [{kind: all}]", false},
		{"secret", "destinations: [{kind: Secret}]", false},
		{"unknown kind", "destinations: [{kind: Job}]", false},
		{"missing kind", "destinations: [{}]", false},
		{"empty list", "destinations: []", false},
		{"duplicate", "destinations: [{kind: Deployment}, {kind: Deployment}]", false},
		{"mixed all", "destinations: [{kind: ALL}, {kind: Deployment}]", false},
		{"sequential conflict", "strategy: {wait: {type: Sequential, maxConcurrentRollouts: 2}}", false},
		{"zero limit", "strategy: {wait: {maxConcurrentRollouts: 0}}", false},
		{"zero timeout", "strategy: {wait: {timeout: 0s}}", false},
		{"invalid timeout", "strategy: {wait: {timeout: soon}}", false},
		{"negative interval", "source: {pollInterval: -1m}", false},
		{"unknown source", "source: {type: VaultEvents}", false},
		{"unknown match", "strategy: {match: {type: Any}}", false},
		{"unknown update", "strategy: {update: {type: Delete}}", false},
		{"unknown wait", "strategy: {wait: {type: Immediate}}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := &unstructured.Unstructured{}
			obj.SetGroupVersionKind(GroupVersion.WithKind("VaultReloader"))
			obj.SetName("default")
			obj.SetNamespace("team-a")
			var spec map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(tc.spec), &spec))
			obj.Object["spec"] = spec
			err := c.Create(ctx, obj, client.DryRunAll)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.True(t, apierrors.IsInvalid(err), "expected Invalid, got %v", err)
		})
	}

	t.Run("namespace and status", func(t *testing.T) {
		obj := &VaultReloader{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "team-a"}}
		require.True(t, apierrors.IsInvalid(c.Create(ctx, obj)))
		obj.Name = "default"
		obj.Status.Tracked = 10
		require.NoError(t, c.Create(ctx, obj))
		require.Zero(t, obj.Status.Tracked)
		require.False(t, obj.Spec.Suspend)
		require.NoError(t, c.Create(ctx, &VaultReloader{ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: "team-b"}}))
		var list VaultReloaderList
		require.NoError(t, c.List(ctx, &list))
		require.Len(t, list.Items, 2)
		for _, field := range []string{"observedGeneration", "tracked", "pending", "failed"} {
			patch := client.RawPatch(types.MergePatchType, fmt.Appendf(nil, `{"status":{%q:-1}}`, field))
			err := c.Status().Patch(ctx, obj.DeepCopy(), patch)
			require.True(t, apierrors.IsInvalid(err), "%s: expected Invalid, got %v", field, err)
		}
		generation := obj.Generation
		obj.Spec.Suspend = true
		obj.Status.Targets = []TargetState{{
			Kind: "Deployment", Name: "api", UID: "uid-1", Config: "config-hash", Phase: "Pending",
			Versions: map[string]Version{"path-hash": {Version: 2}}, DesiredRevision: "next",
		}}
		expected := obj.DeepCopy().Status
		require.NoError(t, c.Status().Update(ctx, obj))
		require.False(t, obj.Spec.Suspend)
		require.Equal(t, generation, obj.Generation)
		for _, value := range []string{"true", "null"} {
			patch := client.RawPatch(types.MergePatchType, fmt.Appendf(nil, `{"spec":{"suspend":%s}}`, value))
			require.NoError(t, c.Patch(ctx, obj, patch))
			fresh := &VaultReloader{}
			require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(obj), fresh))
			require.Equal(t, value == "true", fresh.Spec.Suspend)
			require.Greater(t, fresh.Generation, generation)
			generation = fresh.Generation
			require.Equal(t, expected, fresh.Status)
		}
	})

	// A GitOps client must be able to change a minimal CR without forcing ownership
	// of server defaults or retaining ALL alongside a more specific destination.
	t.Run("server-side apply", func(t *testing.T) {
		for _, step := range []struct {
			spec      string
			suspended bool
			kind      string
		}{
			{"", false, "ALL"},
			{"suspend: true", true, "ALL"},
			{"{}", false, "ALL"},
			{"destinations: [{kind: Deployment}]", false, "Deployment"},
			{"destinations: [{kind: ALL}]", false, "ALL"},
			{"destinations: [{kind: StatefulSet}]", false, "StatefulSet"},
			{"", false, "ALL"},
		} {
			obj := &unstructured.Unstructured{}
			obj.SetGroupVersionKind(GroupVersion.WithKind("VaultReloader"))
			obj.SetNamespace("team-c")
			obj.SetName("default")
			if step.spec != "" {
				var spec map[string]any
				require.NoError(t, yaml.Unmarshal([]byte(step.spec), &spec))
				obj.Object["spec"] = spec
			}
			require.NoError(t, c.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner("gitops")), step.spec)
			var got VaultReloader
			require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(obj), &got))
			require.Equal(t, step.suspended, got.Spec.Suspend)
			require.Equal(t, []Destination{{Kind: step.kind}}, got.Spec.WithDefaults().Destinations)
		}
	})
}
