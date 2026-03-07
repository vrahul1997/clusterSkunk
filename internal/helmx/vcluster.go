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

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/discovery"
	cachediscovery "k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

type inClusterRESTClientGetter struct {
	namespace string
}

func (g *inClusterRESTClientGetter) ToRESTConfig() (*rest.Config, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("in-cluster config: %w", err)
	}
	return cfg, nil
}

func (g *inClusterRESTClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	cfg, err := g.ToRESTConfig()
	if err != nil {
		return nil, err
	}

	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("new discovery client: %w", err)
	}
	return cachediscovery.NewMemCacheClient(dc), nil
}

func (g *inClusterRESTClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	dc, err := g.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}
	return restmapper.NewDeferredDiscoveryRESTMapper(dc), nil
}

func (g *inClusterRESTClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	return clientcmd.NewDefaultClientConfig(
		clientcmdapi.Config{},
		&clientcmd.ConfigOverrides{
			Context: clientcmdapi.Context{
				Namespace: g.namespace,
			},
		},
	)
}

func newRESTClientGetter(namespace string) genericclioptions.RESTClientGetter {
	flags := genericclioptions.NewConfigFlags(false)
	if _, err := flags.ToRESTConfig(); err == nil {
		return flags
	}
	return &inClusterRESTClientGetter{namespace: namespace}
}

func initActionConfig(namespace string) (*action.Configuration, error) {
	actionConfig := new(action.Configuration)
	if err := actionConfig.Init(
		newRESTClientGetter(namespace),
		namespace,
		os.Getenv("HELM_DRIVER"),
		func(string, ...any) {},
	); err != nil {
		return nil, fmt.Errorf("helm init: %w", err)
	}
	return actionConfig, nil
}

// IsReleaseDeployed returns true if the Helm release exists and is in a deployed state.
// It is used to avoid running "upgrade --install" on every reconcile, which can cause
// status flapping (Ready -> Installing -> Ready).
func IsReleaseDeployed(namespace, releaseName string) (bool, error) {
	actionConfig, err := initActionConfig(namespace)
	if err != nil {
		return false, err
	}

	get := action.NewGet(actionConfig)
	rel, err := get.Run(releaseName)
	if err != nil {
		// Release doesn't exist
		if errors.Is(err, driver.ErrReleaseNotFound) || strings.Contains(err.Error(), "release: not found") {
			return false, nil
		}
		return false, fmt.Errorf("helm get: %w", err)
	}

	if rel == nil {
		return false, nil
	}

	st := rel.Info.Status
	return st == release.StatusDeployed, nil
}

// EnsureVClusterInstalled installs/upgrades the vCluster Helm release only if needed.
// Returns (applied=true) when it actually ran a Helm apply.
func EnsureVClusterInstalled(namespace, releaseName, chartVersion string) (bool, error) {
	deployed, err := IsReleaseDeployed(namespace, releaseName)
	if err != nil {
		return false, err
	}
	if deployed {
		return false, nil
	}
	if err := InstallOrUpgradeVCluster(namespace, releaseName, chartVersion); err != nil {
		return false, err
	}
	return true, nil
}

// InstallOrUpgradeVCluster ensures the vCluster chart is installed in namespace.
// It behaves like: helm upgrade --install vcluster <chart>
func InstallOrUpgradeVCluster(namespace, releaseName, chartVersion string) error {
	const repoURL = "https://charts.loft.sh"
	const chartName = "vcluster"

	actionConfig, err := initActionConfig(namespace)
	if err != nil {
		return err
	}

	settings := cli.New()
	settings.RepositoryConfig = filepath.Join(os.TempDir(), "helm", "repositories.yaml")
	settings.RepositoryCache = filepath.Join(os.TempDir(), "helm", "repository")
	if err := os.MkdirAll(filepath.Dir(settings.RepositoryConfig), 0o755); err != nil {
		return fmt.Errorf("ensure repo config dir: %w", err)
	}
	if err := os.MkdirAll(settings.RepositoryCache, 0o755); err != nil {
		return fmt.Errorf("ensure repo cache dir: %w", err)
	}

	chartURL, err := repo.FindChartInRepoURL(
		repoURL, chartName, chartVersion,
		"", "", "", getter.All(settings),
	)
	if err != nil {
		return fmt.Errorf("find chart: %w", err)
	}

	cp := action.ChartPathOptions{Version: chartVersion}
	chartPath, err := cp.LocateChart(chartURL, settings)
	if err != nil {
		return fmt.Errorf("locate chart: %w", err)
	}

	ch, err := loader.Load(chartPath)
	if err != nil {
		return fmt.Errorf("load chart: %w", err)
	}

	values := map[string]any{}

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
			if chartVersion != "" {
				ins.Version = chartVersion
			}
			if _, ierr := ins.Run(ch, values); ierr != nil {
				return fmt.Errorf("install vcluster (replace): %w", ierr)
			}
			return nil
		}
		return fmt.Errorf("install/upgrade vcluster: %w", err)
	}

	return nil
}

// UninstallVCluster removes the Helm release from the namespace.
// If the release is already gone, it returns nil.
func UninstallVCluster(namespace, releaseName string) error {
	actionConfig, err := initActionConfig(namespace)
	if err != nil {
		return err
	}

	un := action.NewUninstall(actionConfig)
	if _, err := un.Run(releaseName); err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) || strings.Contains(err.Error(), "release: not found") {
			return nil
		}
		return fmt.Errorf("helm uninstall: %w", err)
	}
	return nil
}
