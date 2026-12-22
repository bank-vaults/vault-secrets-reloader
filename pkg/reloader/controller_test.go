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
