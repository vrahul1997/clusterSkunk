/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// VClusterSkunkPhase is a simple high-level state of the CR
type VClusterSkunkPhase string

const (
	PhasePending    VClusterSkunkPhase = "Pending"
	PhaseInstalling VClusterSkunkPhase = "Installing"
	PhaseReady      VClusterSkunkPhase = "Ready"
	PhaseDeleting   VClusterSkunkPhase = "Deleting"
	PhaseExpired    VClusterSkunkPhase = "Expired"
	PhaseError      VClusterSkunkPhase = "Error"
)

// VClusterSkunkSpec defines the desired state of VClusterSkunk.
// MVP: user only provides the vCluster name; the controller derives namespace and Helm release name.
type VClusterSkunkSpec struct {
	// TTLMinutes defines how long the vCluster should live before being automatically deleted.
	// If zero, the vCluster will not expire.
	// +optional
	TTLMinutes int32 `json:"ttlMinutes,omitempty"`

	// AllowFinalizerRemovalWithOrphanedPVs acknowledges manual responsibility for
	// storage cleanup and allows clusterSkunk to remove its finalizer even if PVs
	// tied to this ephemeral environment still exist.
	//
	// Keep this false unless you have verified the remaining PVs/backing disks and
	// intentionally want CR deletion to continue.
	// +optional
	AllowFinalizerRemovalWithOrphanedPVs bool `json:"allowFinalizerRemovalWithOrphanedPVs,omitempty"`
}

// VClusterSkunkStatus defines the observed state of VClusterSkunk.
type VClusterSkunkStatus struct {
	// Phase is high level, human readable state.
	// Example: Pending, Installing, Ready, Deleting, Expired, Error
	// +kubebuilder:validation:Enum=Pending;Installing;Ready;Deleting;Expired;Error
	// +optional
	Phase VClusterSkunkPhase `json:"phase,omitempty"`

	// Message provides a short explanation of the current phase (useful for errors).
	// +optional
	Message string `json:"message,omitempty"`

	// ReleaseName is the Helm release name derived by the controller
	// +optional
	ReleaseName string `json:"releaseName,omitempty"`

	// TargetNamespace is the namespace created/used for this vCluster.
	// +optional
	TargetNamespace string `json:"targetNamespace,omitempty"`

	// ExpireAt is the computed expiry time based on creationTimestamp + ttlMinutes.
	// If nil, TTL is disabled.
	// +optional
	ExpireAt *metav1.Time `json:"expireAt,omitempty"`

	// ObservedGeneration is the most recent generation observed by the controller.
	// Helps users know status matches the latest spec.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions represent the current state of the VClusterSkunk resource.
	// Each condition has a unique type and reflects the status of a specific aspect of the resource.
	//
	// Standard condition types include:
	// - "Available": the resource is fully functional
	// - "Progressing": the resource is being created or updated
	// - "Degraded": the resource failed to reach or maintain its desired state
	//
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`,description="Current phase"
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.status.targetNamespace`,description="Target namespace"
// +kubebuilder:printcolumn:name="Release",type=string,JSONPath=`.status.releaseName`,description="Helm release"
// +kubebuilder:printcolumn:name="ExpireAt",type=string,JSONPath=`.status.expireAt`,description="TTL expiry time"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// VClusterSkunk is the Schema for the vclusterskunks API
type VClusterSkunk struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// spec defines the desired state of VClusterSkunk
	// +required
	Spec VClusterSkunkSpec `json:"spec"`

	// status defines the observed state of VClusterSkunk
	// +optional
	Status VClusterSkunkStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// VClusterSkunkList contains a list of VClusterSkunk
type VClusterSkunkList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []VClusterSkunk `json:"items"`
}

func init() {
	SchemeBuilder.Register(&VClusterSkunk{}, &VClusterSkunkList{})
}
