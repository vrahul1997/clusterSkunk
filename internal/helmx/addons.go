package helmx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/repo"
	"helm.sh/helm/v3/pkg/storage/driver"

	"k8s.io/cli-runtime/pkg/genericclioptions"
)

func initActionConfigWithKubeconfig(kubeconfig []byte, namespace string) (*action.Configuration, func(), error) {
	getter, cleanup, err := newKubeconfigRESTClientGetter(kubeconfig, namespace)
	if err != nil {
		return nil, nil, err
	}

	actionConfig := new(action.Configuration)
	if err := actionConfig.Init(getter, namespace, os.Getenv("HELM_DRIVER"), func(string, ...any) {}); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("helm init from kubeconfig: %w", err)
	}

	return actionConfig, cleanup, nil
}

func newKubeconfigRESTClientGetter(kubeconfig []byte, namespace string) (genericclioptions.RESTClientGetter, func(), error) {
	if len(kubeconfig) == 0 {
		return nil, nil, errors.New("empty kubeconfig")
	}

	tmpFile, err := os.CreateTemp(os.TempDir(), "clusterskunk-vcluster-kubeconfig-*.yaml")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp kubeconfig file: %w", err)
	}

	cleanup := func() {
		_ = os.Remove(tmpFile.Name())
	}

	if _, err := tmpFile.Write(kubeconfig); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return nil, nil, fmt.Errorf("write kubeconfig to temp file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("close temp kubeconfig file: %w", err)
	}

	path := tmpFile.Name()
	ns := namespace
	flags := genericclioptions.NewConfigFlags(false)
	flags.KubeConfig = &path
	flags.Namespace = &ns

	return flags, cleanup, nil
}

// IsReleaseDeployedWithKubeconfig returns true if release exists and is deployed in the target virtual cluster.
func IsReleaseDeployedWithKubeconfig(kubeconfig []byte, namespace, releaseName string) (bool, error) {
	actionConfig, cleanup, err := initActionConfigWithKubeconfig(kubeconfig, namespace)
	if err != nil {
		return false, err
	}
	defer cleanup()

	get := action.NewGet(actionConfig)
	rel, err := get.Run(releaseName)
	if err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) || strings.Contains(err.Error(), "release: not found") {
			return false, nil
		}
		return false, fmt.Errorf("helm get: %w", err)
	}

	if rel == nil {
		return false, nil
	}

	return rel.Info.Status == release.StatusDeployed, nil
}

// EnsureRepoChartInstalledWithKubeconfig ensures chart from repo is installed in the target virtual cluster.
// Returns applied=true when a Helm install/upgrade was executed.
func EnsureRepoChartInstalledWithKubeconfig(
	kubeconfig []byte,
	namespace string,
	releaseName string,
	repoURL string,
	chartName string,
	chartVersion string,
	values map[string]any,
) (bool, error) {
	deployed, err := IsReleaseDeployedWithKubeconfig(kubeconfig, namespace, releaseName)
	if err != nil {
		return false, err
	}
	if deployed {
		return false, nil
	}

	actionConfig, cleanup, err := initActionConfigWithKubeconfig(kubeconfig, namespace)
	if err != nil {
		return false, err
	}
	defer cleanup()

	settings := cli.New()
	settings.RepositoryConfig = filepath.Join(os.TempDir(), "helm", "repositories.yaml")
	settings.RepositoryCache = filepath.Join(os.TempDir(), "helm", "repository")
	if err := os.MkdirAll(filepath.Dir(settings.RepositoryConfig), 0o755); err != nil {
		return false, fmt.Errorf("ensure repo config dir: %w", err)
	}
	if err := os.MkdirAll(settings.RepositoryCache, 0o755); err != nil {
		return false, fmt.Errorf("ensure repo cache dir: %w", err)
	}

	chartURL, err := repo.FindChartInRepoURL(repoURL, chartName, chartVersion, "", "", "", getter.All(settings))
	if err != nil {
		return false, fmt.Errorf("find chart: %w", err)
	}

	cp := action.ChartPathOptions{Version: chartVersion}
	chartPath, err := cp.LocateChart(chartURL, settings)
	if err != nil {
		return false, fmt.Errorf("locate chart: %w", err)
	}

	ch, err := loader.Load(chartPath)
	if err != nil {
		return false, fmt.Errorf("load chart: %w", err)
	}

	up := action.NewUpgrade(actionConfig)
	up.Namespace = namespace
	up.Install = true
	if chartVersion != "" {
		up.Version = chartVersion
	}

	if _, err := up.Run(releaseName, ch, values); err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) || strings.Contains(err.Error(), "has no deployed releases") {
			ins := action.NewInstall(actionConfig)
			ins.Namespace = namespace
			ins.ReleaseName = releaseName
			ins.Replace = true
			ins.CreateNamespace = true
			if chartVersion != "" {
				ins.Version = chartVersion
			}
			if _, ierr := ins.Run(ch, values); ierr != nil {
				return false, fmt.Errorf("install chart (replace): %w", ierr)
			}
			return true, nil
		}
		return false, fmt.Errorf("install/upgrade chart: %w", err)
	}

	return true, nil
}

// UninstallReleaseWithKubeconfig removes release from virtual cluster namespace.
func UninstallReleaseWithKubeconfig(kubeconfig []byte, namespace, releaseName string) error {
	actionConfig, cleanup, err := initActionConfigWithKubeconfig(kubeconfig, namespace)
	if err != nil {
		return err
	}
	defer cleanup()

	un := action.NewUninstall(actionConfig)
	if _, err := un.Run(releaseName); err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) || strings.Contains(err.Error(), "release: not found") {
			return nil
		}
		return fmt.Errorf("helm uninstall: %w", err)
	}

	return nil
}
