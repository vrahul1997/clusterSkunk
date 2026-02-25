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
	"helm.sh/helm/v3/pkg/repo"
	"helm.sh/helm/v3/pkg/storage/driver"

	"k8s.io/cli-runtime/pkg/genericclioptions"
)

// InstallOrUpgradeVCluster ensures the vCluster chart is installed in namespace.
// It behaves like: helm upgrade --install vcluster <chart>
func InstallOrUpgradeVCluster(namespace, releaseName, chartVersion string) error {
	const repoURL = "https://charts.loft.sh"
	const chartName = "vcluster"

	flags := genericclioptions.NewConfigFlags(false)

	actionConfig := new(action.Configuration)
	if err := actionConfig.Init(flags, namespace, os.Getenv("HELM_DRIVER"), func(string, ...interface{}) {}); err != nil {
		return fmt.Errorf("helm init: %w", err)
	}

	settings := cli.New()
	settings.RepositoryConfig = filepath.Join(os.TempDir(), "helm-repositories.yaml")
	settings.RepositoryCache = filepath.Join(os.TempDir(), "helm-cache")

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

	values := map[string]interface{}{}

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
	flags := genericclioptions.NewConfigFlags(false)

	actionConfig := new(action.Configuration)
	if err := actionConfig.Init(flags, namespace, os.Getenv("HELM_DRIVER"), func(string, ...interface{}) {}); err != nil {
		return fmt.Errorf("helm init: %w", err)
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
