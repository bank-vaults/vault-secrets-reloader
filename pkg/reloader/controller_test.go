// Copyright © 2023 Cisco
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

package reloader

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/cache"
)

func TestNewControllerTracksSyncPerInformer(t *testing.T) {
	client := fake.NewClientset()
	apps := informers.NewSharedInformerFactory(client, 0).Apps().V1()
	controller := NewController(slog.New(slog.NewTextHandler(io.Discard, nil)), client, apps.Deployments(), apps.DaemonSets(), apps.StatefulSets())

	kinds := []struct {
		name     string
		informer cache.SharedIndexInformer
		synced   cache.InformerSynced
	}{
		{DeploymentKind, apps.Deployments().Informer(), controller.deploymentsSynced},
		{DaemonSetKind, apps.DaemonSets().Informer(), controller.daemonSetsSynced},
		{StatefulSetKind, apps.StatefulSets().Informer(), controller.statefulSetsSynced},
	}

	for _, kind := range kinds {
		assert.False(t, kind.synced(), "%s reported as synced before its informer started", kind.name)

		go kind.informer.Run(t.Context().Done())
		require.True(t, cache.WaitForCacheSync(t.Context().Done(), kind.informer.HasSynced))

		assert.True(t, kind.synced(), "%s not reported as synced", kind.name)
	}
}

func TestHandlersUntrackWorkload(t *testing.T) {
	const secretRef = "vault:secret/data/app#password"
	optedIn := map[string]string{SecretReloadAnnotationName: "true"}

	events := []struct {
		name  string
		event func(*Controller, func(map[string]string, string) any)
	}{
		{"annotation removed", func(c *Controller, object func(map[string]string, string) any) {
			c.handleObject(object(nil, secretRef))
		}},
		{"annotation set to false", func(c *Controller, object func(map[string]string, string) any) {
			c.handleObject(object(map[string]string{SecretReloadAnnotationName: "false"}, secretRef))
		}},
		{"secret references removed", func(c *Controller, object func(map[string]string, string) any) {
			c.handleObject(object(optedIn, "plain"))
		}},
		{"deleted after annotation removed", func(c *Controller, object func(map[string]string, string) any) {
			c.handleObjectDelete(object(nil, secretRef))
		}},
		{"deletion seen as tombstone", func(c *Controller, object func(map[string]string, string) any) {
			c.handleObjectDelete(cache.DeletedFinalStateUnknown{Obj: object(nil, secretRef)})
		}},
	}

	meta := metav1.ObjectMeta{Name: "app", Namespace: "default"}
	kinds := map[string]func(corev1.PodTemplateSpec) any{
		DeploymentKind: func(template corev1.PodTemplateSpec) any {
			return &appsv1.Deployment{ObjectMeta: meta, Spec: appsv1.DeploymentSpec{Template: template}}
		},
		DaemonSetKind: func(template corev1.PodTemplateSpec) any {
			return &appsv1.DaemonSet{ObjectMeta: meta, Spec: appsv1.DaemonSetSpec{Template: template}}
		},
		StatefulSetKind: func(template corev1.PodTemplateSpec) any {
			return &appsv1.StatefulSet{ObjectMeta: meta, Spec: appsv1.StatefulSetSpec{Template: template}}
		},
	}

	for kind, newWorkload := range kinds {
		object := func(annotations map[string]string, value string) any {
			return newWorkload(corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Annotations: annotations},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{
					Env: []corev1.EnvVar{{Name: "PASSWORD", Value: value}},
				}}},
			})
		}

		for _, tt := range events {
			t.Run(kind+" "+tt.name, func(t *testing.T) {
				controller := &Controller{
					logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
					workloadSecrets: newWorkloadSecrets(),
				}
				other := workload{name: "other", namespace: "default", kind: kind}
				controller.workloadSecrets.Store(other, []string{"secret/data/app"})

				controller.handleObject(object(optedIn, secretRef))
				require.Contains(t, controller.workloadSecrets.GetWorkloadSecretsMap(), workload{name: "app", namespace: "default", kind: kind})

				tt.event(controller, object)

				assert.Equal(t, map[workload][]string{other: {"secret/data/app"}}, controller.workloadSecrets.GetWorkloadSecretsMap())
			})
		}
	}
}
