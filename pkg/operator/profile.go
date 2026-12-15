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
	"errors"
	"fmt"
	"regexp"
	"strings"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

var profileResource = schema.GroupVersionResource{Group: "vault.security.bank-vaults.io", Version: "v1alpha1", Resource: "vaultinjectionprofiles"}
var literalKVPath = regexp.MustCompile(`^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$`)

func (r *namespaceRuntime) profileSource(ctx context.Context, w Workload, name string) (Source, error) {
	c := r.controller
	if c.options.ProfileReloaderRole == "" {
		return Source{}, errors.New("injection profile reloads are disabled")
	}
	if r.namespace == "" || w.Namespace != r.namespace || len(validation.IsDNS1123Subdomain(name)) > 0 {
		return Source{}, errors.New("invalid local injection profile reference")
	}
	if w.Template.Annotations[profileReload] != "true" {
		return Source{}, errors.New("profile reload is not requested")
	}
	for key := range w.Template.Annotations {
		if strings.HasPrefix(key, prefix) || strings.HasPrefix(key, deprecatedPrefix) || key == VaultRoleAnnotation || key == OptIn {
			return Source{}, fmt.Errorf("annotation %s conflicts with injection profile", key)
		}
	}
	profile, err := c.dynamic.Resource(profileResource).Namespace(r.namespace).Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return Source{}, fmt.Errorf("cannot read injection profile %s: %w", name, err)
	}
	allowed, _, err := unstructured.NestedBool(profile.Object, "spec", "allowReload")
	if err != nil || !allowed || profile.GetDeletionTimestamp() != nil {
		return Source{}, errors.New("injection profile does not permit reload")
	}
	account := w.Template.Spec.ServiceAccountName
	if account == "" {
		account = "default"
	}
	required, _, err := unstructured.NestedString(profile.Object, "spec", "serviceAccountName")
	if err != nil || account != required {
		return Source{}, errors.New("workload ServiceAccount does not match injection profile")
	}
	paths, _, err := unstructured.NestedStringSlice(profile.Object, "spec", "paths")
	if err != nil || len(paths) == 0 {
		return Source{}, errors.New("missing injection profile paths")
	}
	for _, path := range paths {
		if !literalKVPath.MatchString(path) {
			return Source{}, errors.New("invalid injection profile path")
		}
	}
	// Only the approved profile paths and controller-owned connection settings
	// are inputs to metadata polling, including the fresh check before a patch.
	w.Template = core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Annotations: map[string]string{
		VaultRoleAnnotation:        c.options.ProfileReloaderRole,
		prefix + "vault-from-path": strings.Join(paths, ","),
	}}}
	return parseSource(w, c.options)
}
