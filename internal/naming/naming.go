package naming

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	nsPrefix          = "vcluster-"
	maxDNSLabelLength = 63
)

// ValidateCRName ensures we can safely derive Helm release + namespace names.
func ValidateCRName(crName string) error {
	name := strings.TrimSpace(crName)
	if name == "" {
		return fmt.Errorf("metadata.name is empty")
	}

	// Kubernetes names (namespaces, most resource names) must be DNS-1123 labels.
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("metadata.name must be a DNS-1123 label: %s", strings.Join(errs, "; "))
	}

	if len(name) > maxDNSLabelLength {
		return fmt.Errorf("metadata.name too long: got %d, max %d", len(name), maxDNSLabelLength)
	}

	derivedNS := nsPrefix + name
	if len(derivedNS) > maxDNSLabelLength {
		return fmt.Errorf("derived namespace too long: %q (len=%d) max=%d", derivedNS, len(derivedNS), maxDNSLabelLength)
	}
	return nil
}

// ReleaseName returns the HELM release name (we use CR name as source of truth)
func ReleaseName(crName string) string {
	return crName
}

// TargetNamespace return the namespace where vcluster will be installed.
func TargetNamespace(crName string) string {
	return "vcluster-" + crName
}
