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

// Package v1alpha1 defines the namespaced VaultReloader API.
// +kubebuilder:object:generate=true
// +groupName=secrets-reloader.security.bank-vaults.io
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion identifies this version of the VaultReloader API.
var GroupVersion = schema.GroupVersion{Group: "secrets-reloader.security.bank-vaults.io", Version: "v1alpha1"}

// AddToScheme registers VaultReloader and its list type.
func AddToScheme(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(GroupVersion, &VaultReloader{}, &VaultReloaderList{})
	metav1.AddToGroupVersion(scheme, GroupVersion)
	return nil
}
