// Copyright © 2026 Contributors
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

package operator

import (
	"context"
	"testing"
	"time"

	api "github.com/bank-vaults/vault-secrets-reloader/api/v1alpha1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestProfileRotationAndRevocation(t *testing.T) {
	ctx := context.Background()
	c, k, d, r, list := testController(t, "reports")
	dep := testDeployment("reports", "app")
	dep.Spec.Template.Annotations = map[string]string{injectionProfile: "app", profileReload: "true"}
	dep.Spec.Template.Spec.ServiceAccountName = "api"
	if _, err := k.AppsV1().Deployments("reports").Update(ctx, dep, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := list[0].GetStore().Update(dep); err != nil {
		t.Fatal(err)
	}
	w, err := workloadOf(dep)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.sourceFor(ctx, w); err == nil {
		t.Fatal("disabled profiles accepted")
	}
	c.options.ProfileReloaderRole = "controller-metadata"
	c.options.DefaultAddress = "http://vault.test"
	profiles := d.Resource(profileResource).Namespace("reports")
	profile := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "vault.security.bank-vaults.io/v1alpha1", "kind": "VaultInjectionProfile",
		"metadata": map[string]interface{}{"name": "app", "namespace": "reports"},
		"spec":     map[string]interface{}{"role": "api", "serviceAccountName": "api", "paths": []interface{}{"secret/data/reports/app"}, "allowReload": true},
	}}
	if _, err = profiles.Create(ctx, profile, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	source, err := r.sourceFor(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	if source.Role != "controller-metadata" || len(source.Paths) != 1 || source.Paths[0] != "secret/data/reports/app" {
		t.Fatalf("unexpected metadata source: %+v", source)
	}
	reconcile := func() {
		t.Helper()
		if err := r.reconcile(ctx, list); err != nil {
			t.Fatal(err)
		}
	}
	reconcile()
	for version := int64(1); version <= 2; version++ {
		entry := c.poller.entries[pollKey(source, source.Paths[0])]
		if entry == nil {
			t.Fatal("missing profile subscription")
		}
		entry.observation = Observation{Version: api.Version{Version: version}, Success: time.Now()}
		reconcile()
		if got := patchCount(k); got != int(version)-1 {
			t.Fatalf("version %d: unexpected patch count %d", version, got)
		}
	}
	if err := unstructured.SetNestedField(profile.Object, false, "spec", "allowReload"); err != nil {
		t.Fatal(err)
	}
	if _, err = profiles.Update(ctx, profile, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = r.sourceFor(ctx, w); err == nil {
		t.Fatal("accepted revoked reload permission")
	}
	reconcile()
	if len(c.poller.entries) != 0 || patchCount(k) != 1 {
		t.Fatal("subscription survived revocation or extra patch sent")
	}
}
