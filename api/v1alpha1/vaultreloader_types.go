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
	"cmp"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:subresource:status
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'default'",message="VaultReloader must be named default"
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Tracked",type=integer,JSONPath=".status.tracked"
// +kubebuilder:printcolumn:name="Pending",type=integer,JSONPath=".status.pending"
// +kubebuilder:printcolumn:name="Failed",type=integer,JSONPath=".status.failed"
// +kubebuilder:printcolumn:name="Suspended",type=boolean,JSONPath=".spec.suspend"

// VaultReloader configures reloading for opted-in workloads in its namespace.
type VaultReloader struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec is optional to keep server-side apply from owning implicit defaults.
	Spec   VaultReloaderSpec   `json:"spec,omitempty"`
	Status VaultReloaderStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// VaultReloaderList contains VaultReloader resources.
type VaultReloaderList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []VaultReloader `json:"items"`
}

// VaultReloaderSpec defines the source, workload selection and rollout policy.
type VaultReloaderSpec struct {
	// Suspend pauses polling and new rollouts while preserving recorded revisions.
	// +kubebuilder:default:=false
	Suspend bool `json:"suspend,omitempty"`

	// +kubebuilder:default:={}
	Source Source `json:"source,omitempty"`

	// Destinations restricts the workloads eligible for reloading. All require opt-in.
	// Omit the list to select all supported kinds.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=3
	// +kubebuilder:validation:XValidation:rule="size(self) == 1 || !self.exists(d, d.kind == 'ALL')",message="ALL must be the only destination"
	// +listType=map
	// +listMapKey=kind
	Destinations []Destination `json:"destinations,omitempty"`

	// +kubebuilder:default:={}
	Strategy Strategy `json:"strategy,omitempty"`
}

// WithDefaults resolves the policy even when spec was omitted entirely.
// The API server only defaults nested fields when their parent exists.
func (s VaultReloaderSpec) WithDefaults() VaultReloaderSpec {
	s.Source.Type = cmp.Or(s.Source.Type, "VaultKVv2")
	if s.Destinations == nil {
		s.Destinations = []Destination{{Kind: "ALL"}}
	}
	s.Strategy.Match.Type = cmp.Or(s.Strategy.Match.Type, "WorkloadReferences")
	s.Strategy.Update.Type = cmp.Or(s.Strategy.Update.Type, "PatchPodTemplate")
	s.Strategy.Wait.Type = cmp.Or(s.Strategy.Wait.Type, "Parallel")
	if s.Strategy.Wait.Timeout == nil {
		s.Strategy.Wait.Timeout = &metav1.Duration{Duration: 10 * time.Minute}
	}
	return s
}

// Source configures metadata polling. Workloads supply their own Vault references.
type Source struct {
	// +kubebuilder:default=VaultKVv2
	// +kubebuilder:validation:Enum=VaultKVv2
	Type string `json:"type,omitempty"`

	// PollInterval inherits the operator interval when omitted.
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="pollInterval must be a positive duration"
	PollInterval *metav1.Duration `json:"pollInterval,omitempty"`
}

// Destination selects workloads by kind and optionally by their object labels.
type Destination struct {
	// +kubebuilder:validation:Enum=ALL;Deployment;StatefulSet;DaemonSet
	Kind     string                `json:"kind"`
	Selector *metav1.LabelSelector `json:"selector,omitempty"`
}

// Strategy controls how the namespace matches changes and schedules rollouts.
type Strategy struct {
	// +kubebuilder:default:={}
	Match MatchStrategy `json:"match,omitempty"`
	// +kubebuilder:default:={}
	Update UpdateStrategy `json:"update,omitempty"`
	// +kubebuilder:default:={}
	Wait WaitStrategy `json:"wait,omitempty"`
}

// MatchStrategy identifies workloads that reference a changed Vault path.
type MatchStrategy struct {
	// +kubebuilder:default=WorkloadReferences
	// +kubebuilder:validation:Enum=WorkloadReferences
	Type string `json:"type,omitempty"`
}

// UpdateStrategy selects how to trigger a rollout.
type UpdateStrategy struct {
	// +kubebuilder:default=PatchPodTemplate
	// +kubebuilder:validation:Enum=PatchPodTemplate
	Type string `json:"type,omitempty"`
}

// WaitStrategy controls the number of rollouts awaiting completion.
// +kubebuilder:validation:XValidation:rule="self.type != 'Sequential' || !has(self.maxConcurrentRollouts) || self.maxConcurrentRollouts == 1",message="Sequential allows only one rollout at a time"
type WaitStrategy struct {
	// +kubebuilder:default=Parallel
	// +kubebuilder:validation:Enum=Parallel;Sequential
	Type string `json:"type,omitempty"`

	// MaxConcurrentRollouts defaults to five for Parallel and one for Sequential.
	// +kubebuilder:validation:Minimum=1
	MaxConcurrentRollouts *int32 `json:"maxConcurrentRollouts,omitempty"`

	// Timeout limits how long a rollout occupies a slot.
	// +kubebuilder:default="10m"
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="timeout must be a positive duration"
	Timeout *metav1.Duration `json:"timeout,omitempty"`
}

// RolloutLimit returns the per-namespace limit before applying operator-wide caps.
func (w WaitStrategy) RolloutLimit() int32 {
	if w.Type == "Sequential" {
		return 1
	}
	if w.MaxConcurrentRollouts != nil {
		return *w.MaxConcurrentRollouts
	}
	return 5
}

// VaultReloaderStatus records progress across reconciliations and restarts.
type VaultReloaderStatus struct {
	// +kubebuilder:validation:Minimum=0
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=16
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// +optional
	// +kubebuilder:validation:Minimum=0
	Tracked int32 `json:"tracked"`
	// +optional
	// +kubebuilder:validation:Minimum=0
	Pending int32 `json:"pending"`
	// +optional
	// +kubebuilder:validation:Minimum=0
	Failed int32 `json:"failed"`
	// +kubebuilder:validation:MaxItems=1000
	Targets []TargetState `json:"targets,omitempty"`
}

// TargetState ties recorded versions and revisions to one workload instance.
type TargetState struct {
	// +kubebuilder:validation:Enum=Deployment;StatefulSet;DaemonSet
	Kind string `json:"kind"`
	Name string `json:"name"`
	UID  string `json:"uid"`
	// Config is a digest of the source configuration.
	Config string `json:"config"`
	// Versions is keyed by path digest.
	// +kubebuilder:validation:MaxProperties=1000
	Versions           map[string]Version `json:"versions,omitempty"`
	DesiredRevision    string             `json:"desiredRevision,omitempty"`
	RequestedRevision  string             `json:"requestedRevision,omitempty"`
	ObservedRevision   string             `json:"observedRevision,omitempty"`
	Phase              string             `json:"phase"`
	LastSuccessfulPoll *metav1.Time       `json:"lastSuccessfulPoll,omitempty"`
	RequestedAt        *metav1.Time       `json:"requestedAt,omitempty"`
	Message            string             `json:"message,omitempty"`
}

// Version records KV v2 metadata, including creation times to detect recreation.
type Version struct {
	// +kubebuilder:validation:Minimum=1
	Version    int64  `json:"version"`
	Created    string `json:"created,omitempty"`
	KeyCreated string `json:"keyCreated,omitempty"`
}
