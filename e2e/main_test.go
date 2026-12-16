// Copyright © 2023 Bank-Vaults Maintainers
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

//go:build e2e

package e2e

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	klog "k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/e2e-framework/klient/conf"
	"sigs.k8s.io/e2e-framework/klient/decoder"
	"sigs.k8s.io/e2e-framework/klient/k8s/resources"
	"sigs.k8s.io/e2e-framework/klient/wait"
	"sigs.k8s.io/e2e-framework/klient/wait/conditions"
	"sigs.k8s.io/e2e-framework/pkg/env"
	"sigs.k8s.io/e2e-framework/pkg/envconf"
	"sigs.k8s.io/e2e-framework/pkg/envfuncs"
	"sigs.k8s.io/e2e-framework/support/kind"
	"sigs.k8s.io/e2e-framework/third_party/helm"
)

const defaultTimeout = 3 * time.Minute

var testenv env.Environment

func TestMain(m *testing.M) {
	// See https://github.com/kubernetes-sigs/e2e-framework/issues/269
	// testenv = env.New()
	testenv = &reverseFinishEnvironment{Environment: env.New()}

	if os.Getenv("LOG_VERBOSE") == "true" {
		flags := flag.NewFlagSet("", flag.ContinueOnError)
		klog.InitFlags(flags)
		if err := flags.Parse([]string{"-v", "4"}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	log.SetLogger(klog.NewKlogr())

	bootstrap := strings.ToLower(os.Getenv("BOOTSTRAP")) != "false"
	useRealCluster := !bootstrap || strings.ToLower(os.Getenv("USE_REAL_CLUSTER")) == "true"

	// Set up cluster
	if useRealCluster {
		path := conf.ResolveKubeConfigFile()
		cfg := envconf.NewWithKubeConfig(path)

		if context := os.Getenv("USE_CONTEXT"); context != "" {
			cfg.WithKubeContext(context)
		}

		// See https://github.com/kubernetes-sigs/e2e-framework/issues/269
		// testenv = env.NewWithConfig(cfg)
		testenv = &reverseFinishEnvironment{Environment: env.NewWithConfig(cfg)}
	} else {
		clusterName := envconf.RandomName("vault-secrets-reloader-test", 32)

		kindCluster := kind.NewProvider()
		if v := os.Getenv("KIND_K8S_VERSION"); v != "" {
			// kindCluster = kindCluster.WithVersion(v)
			kindCluster.WithOpts(kind.WithImage("kindest/node:" + v))
		}
		testenv.Setup(envfuncs.CreateClusterWithConfig(kindCluster, clusterName, "kind.yaml"))

		testenv.Finish(envfuncs.DestroyCluster(clusterName))

		if image := os.Getenv("LOAD_IMAGE"); image != "" {
			testenv.Setup(envfuncs.LoadDockerImageToCluster(clusterName, image))
		}

		if imageArchive := os.Getenv("LOAD_IMAGE_ARCHIVE"); imageArchive != "" {
			testenv.Setup(envfuncs.LoadImageArchiveToCluster(clusterName, imageArchive))
		}
	}

	if bootstrap {
		// Install vault-operator
		testenv.Setup(installVaultOperator)
		testenv.Finish(uninstallVaultOperator)

		// Install webhook
		testenv.Setup(envfuncs.CreateNamespace("bank-vaults-infra"), installSecretsWebhook)
		testenv.Finish(uninstallSecretsWebhook, envfuncs.DeleteNamespace("bank-vaults-infra"))

		// Install reloader
		testenv.Setup(installVaultSecretsReloader, optInNamespace)
		testenv.Finish(uninstallVaultSecretsReloader, removeNamespaceOptIn)

		// Unsealing and Vault access only works in the default namespace at the moment
		testenv.Setup(useNamespace("default"))

		testenv.Setup(installVault, waitForVaultTLS)
		testenv.Finish(uninstallVault)
	} else {
		// Unsealing and Vault access only works in the default namespace at the moment
		testenv.Setup(useNamespace("default"))
	}

	os.Exit(testenv.Run(m))
}

func installVaultOperator(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	manager := helm.New(cfg.KubeconfigFile())

	version := "latest"
	if v := os.Getenv("OPERATOR_VERSION"); v != "" {
		version = v
	}

	err := manager.RunInstall(
		helm.WithName("vault-operator"), // This is weird that ReleaseName works differently, but it is what it is
		helm.WithChart("oci://ghcr.io/bank-vaults/helm-charts/vault-operator"),
		helm.WithNamespace("vault-operator"),
		helm.WithArgs("--create-namespace", "--set", "image.tag="+version),
		helm.WithWait(),
		helm.WithTimeout(defaultTimeout.String()),
	)
	if err != nil {
		return ctx, fmt.Errorf("installing vault-operator: %w", err)
	}

	return ctx, nil
}

func uninstallVaultOperator(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	manager := helm.New(cfg.KubeconfigFile())

	err := manager.RunUninstall(
		helm.WithName("vault-operator"),
		helm.WithNamespace("vault-operator"),
		helm.WithWait(),
		helm.WithTimeout(defaultTimeout.String()),
	)
	if err != nil {
		return ctx, fmt.Errorf("uninstalling vault-operator: %w", err)
	}

	return ctx, nil
}

func installSecretsWebhook(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	manager := helm.New(cfg.KubeconfigFile())

	version := "latest"
	if v := os.Getenv("WEBHOOK_VERSION"); v != "" {
		version = v
	}

	err := manager.RunInstall(
		helm.WithName("secrets-webhook"),
		helm.WithChart("oci://ghcr.io/bank-vaults/helm-charts/secrets-webhook"),
		helm.WithNamespace("bank-vaults-infra"),
		helm.WithArgs("--set", "replicaCount=1", "--set", "podsFailurePolicy=Fail", "--set", "secretInit.tag=latest", "--set", "image.tag="+version),
		helm.WithWait(),
		helm.WithTimeout(defaultTimeout.String()),
	)
	if err != nil {
		return ctx, fmt.Errorf("installing secrets-webhook: %w", err)
	}

	return ctx, nil
}

func uninstallSecretsWebhook(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	manager := helm.New(cfg.KubeconfigFile())

	err := manager.RunUninstall(
		helm.WithName("secrets-webhook"),
		helm.WithNamespace("bank-vaults-infra"),
		helm.WithWait(),
		helm.WithTimeout(defaultTimeout.String()),
	)
	if err != nil {
		return ctx, fmt.Errorf("uninstalling secrets-webhook: %w", err)
	}

	return ctx, nil
}

func installVaultSecretsReloader(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	manager := helm.New(cfg.KubeconfigFile())

	version := "latest"
	if v := os.Getenv("RELOADER_VERSION"); v != "" {
		version = v
	}

	chart := "../deploy/charts/vault-secrets-reloader/"
	if v := os.Getenv("HELM_CHART"); v != "" {
		chart = v
	}

	err := manager.RunInstall(
		helm.WithName("vault-secrets-reloader"),
		helm.WithChart(chart),
		helm.WithNamespace("bank-vaults-infra"),
		helm.WithArgs("--set", "image.tag="+version, "--set", "logLevel=debug", "--set", "namespaced.installCRD=true", "--set", "namespaced.vaultAddressAllowlist[0]=https://vault.default.svc:8200", "--set", "namespaced.pollInterval=5s", "--set", "namespaced.reconcileInterval=5s", "--set", "namespaced.accessCheckInterval=5s"),
		helm.WithWait(),
		helm.WithTimeout(defaultTimeout.String()),
	)
	if err != nil {
		return ctx, fmt.Errorf("installing vault-secrets-reloader: %w", err)
	}

	return ctx, nil
}

var vaultReloaderResource = schema.GroupVersionResource{Group: "secrets-reloader.security.bank-vaults.io", Version: "v1alpha1", Resource: "vaultreloaders"}

func optInNamespace(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	kube, err := kubernetes.NewForConfig(cfg.Client().RESTConfig())
	if err != nil {
		return ctx, err
	}
	_, err = kube.RbacV1().RoleBindings("default").Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "vault-secrets-reloader"},
		RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "vault-secrets-reloader-operator"},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "vault-secrets-reloader", Namespace: "bank-vaults-infra"}},
	}, metav1.CreateOptions{})
	if err != nil {
		return ctx, fmt.Errorf("creating namespace role binding: %w", err)
	}
	client, err := dynamic.NewForConfig(cfg.Client().RESTConfig())
	if err != nil {
		return ctx, err
	}
	_, err = client.Resource(vaultReloaderResource).Namespace("default").Create(ctx, &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "secrets-reloader.security.bank-vaults.io/v1alpha1", "kind": "VaultReloader",
		"metadata": map[string]interface{}{"name": "default", "namespace": "default"}, "spec": map[string]interface{}{},
	}}, metav1.CreateOptions{})
	if err != nil {
		return ctx, fmt.Errorf("creating VaultReloader: %w", err)
	}
	return ctx, nil
}

func removeNamespaceOptIn(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	client, err := dynamic.NewForConfig(cfg.Client().RESTConfig())
	if err != nil {
		return ctx, err
	}
	if err = client.Resource(vaultReloaderResource).Namespace("default").Delete(ctx, "default", metav1.DeleteOptions{}); err != nil {
		return ctx, err
	}
	kube, err := kubernetes.NewForConfig(cfg.Client().RESTConfig())
	if err != nil {
		return ctx, err
	}
	return ctx, kube.RbacV1().RoleBindings("default").Delete(ctx, "vault-secrets-reloader", metav1.DeleteOptions{})
}

func uninstallVaultSecretsReloader(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	manager := helm.New(cfg.KubeconfigFile())

	err := manager.RunUninstall(
		helm.WithName("vault-secrets-reloader"),
		helm.WithNamespace("bank-vaults-infra"),
		helm.WithWait(),
		helm.WithTimeout(defaultTimeout.String()),
	)
	if err != nil {
		return ctx, fmt.Errorf("uninstalling vault-secrets-reloader: %w", err)
	}

	return ctx, nil
}

func useNamespace(ns string) env.Func {
	return func(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
		cfg.WithNamespace(ns)

		return ctx, nil
	}
}

func installVault(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	r, err := resources.New(cfg.Client().RESTConfig())
	if err != nil {
		return ctx, err
	}

	err = decoder.DecodeEachFile(
		ctx, os.DirFS("deploy/vault"), "*",
		decoder.CreateHandler(r),
		decoder.MutateNamespace(cfg.Namespace()),
	)
	if err != nil {
		return ctx, err
	}

	statefulSets := &appsv1.StatefulSetList{
		Items: []appsv1.StatefulSet{
			{
				ObjectMeta: metav1.ObjectMeta{Name: "vault", Namespace: cfg.Namespace()},
			},
		},
	}

	// wait for the statefulSet to become available
	err = wait.For(conditions.New(r).ResourcesFound(statefulSets), wait.WithTimeout(defaultTimeout))
	if err != nil {
		return ctx, err
	}

	time.Sleep(5 * time.Second)

	pod := v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "vault-0", Namespace: cfg.Namespace()},
	}

	// wait for the pod to become available
	err = wait.For(conditions.New(r).PodReady(&pod), wait.WithTimeout(defaultTimeout))
	if err != nil {
		return ctx, err
	}

	return ctx, nil
}

func waitForVaultTLS(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	vaultTLSSecrets := &v1.SecretList{
		Items: []v1.Secret{
			{
				ObjectMeta: metav1.ObjectMeta{Name: "vault-tls", Namespace: cfg.Namespace()},
			},
		},
	}

	// wait for the vault-tls secret to become available
	err := wait.For(conditions.New(cfg.Client().Resources()).ResourcesFound(vaultTLSSecrets), wait.WithTimeout(3*time.Minute))
	if err != nil {
		return ctx, err
	}

	return ctx, nil
}

func uninstallVault(ctx context.Context, cfg *envconf.Config) (context.Context, error) {
	r, err := resources.New(cfg.Client().RESTConfig())
	if err != nil {
		return ctx, err
	}

	err = decoder.DecodeEachFile(
		ctx, os.DirFS("deploy/vault"), "*",
		decoder.DeleteHandler(r),
		decoder.MutateNamespace(cfg.Namespace()),
	)

	if err != nil {
		return ctx, err
	}

	return ctx, nil
}

type reverseFinishEnvironment struct {
	env.Environment

	finishFuncs []env.Func
}

// Finish registers funcs that are executed at the end of the test suite in a reverse order.
func (e *reverseFinishEnvironment) Finish(f ...env.Func) env.Environment {
	e.finishFuncs = append(f[:], e.finishFuncs...)

	return e
}

// Run launches the test suite from within a TestMain.
func (e *reverseFinishEnvironment) Run(m *testing.M) int {
	e.Environment.Finish(e.finishFuncs...)

	return e.Environment.Run(m)
}
