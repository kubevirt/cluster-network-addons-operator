package networkaddonsconfig

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/kubevirt/cluster-network-addons-operator/pkg/names"
	"github.com/kubevirt/cluster-network-addons-operator/pkg/render"
)

type checkUnit struct {
	key           string
	shouldExist   bool
	expectedValue string
}

var _ = Describe("Networkaddonsconfig", func() {
	const testDataFile = "testdata/data.yaml"

	DescribeTable("When checking resource availability",
		func(statusCode int, contentType, body string, available, expectError bool) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", contentType)
				w.WriteHeader(statusCode)
				_, _ = fmt.Fprint(w, body)
			}))
			defer server.Close()

			kubeClient, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
			Expect(err).NotTo(HaveOccurred())

			found, err := isResourceAvailable(kubeClient, "networks", "operator.openshift.io", "v1")
			Expect(found).To(Equal(available))
			if expectError {
				Expect(err).To(HaveOccurred())
			} else {
				Expect(err).NotTo(HaveOccurred())
			}
		},
		Entry("it should recognize an available resource",
			http.StatusOK, "application/json", `{}`, true, false),
		Entry("it should recognize a structured not-found response",
			http.StatusNotFound, "application/json",
			`{"kind":"Status","apiVersion":"v1","status":"Failure","message":"the server could not find the requested resource","reason":"NotFound","code":404}`,
			false, false),
		Entry("it should recognize a Kubernetes 1.38 structured not-found response",
			http.StatusNotFound, "application/json",
			`{"kind":"Status","apiVersion":"v1","status":"Failure","message":"404 page not found","reason":"NotFound","code":404}`,
			false, false),
		Entry("it should recognize a plain-text not-found response",
			http.StatusNotFound, "text/plain", "404 page not found\n", false, false),
		Entry("it should propagate a forbidden response even when its message contains the old not-found text",
			http.StatusForbidden, "text/plain", "the server could not find the requested resource", false, true),
		Entry("it should propagate a server error",
			http.StatusInternalServerError, "text/plain", "internal server error", false, true),
	)

	Context("When CR is not labeled", func() {
		var objs []*unstructured.Unstructured

		BeforeEach(func() {
			var err error
			renderData := render.MakeRenderData()
			objs, err = render.RenderTemplate(testDataFile, &renderData)
			Expect(err).NotTo(HaveOccurred())

			crLabels := map[string]string{}
			err = updateObjectsLabels(crLabels, objs)
			Expect(err).NotTo(HaveOccurred())
		})

		It("Should find only default relationship labels", func() {
			appLabelKeys := []checkUnit{
				{
					key:           names.ComponentLabelKey,
					shouldExist:   true,
					expectedValue: names.ComponentLabelDefaultValue,
				},
				{
					key:           names.ManagedByLabelKey,
					shouldExist:   true,
					expectedValue: names.ManagedByLabelDefaultValue,
				},
				{
					key:           names.PartOfLabelKey,
					shouldExist:   false,
					expectedValue: "Invalid",
				},
				{
					key:           names.VersionLabelKey,
					shouldExist:   false,
					expectedValue: "Invalid",
				},
			}

			checkObjectsRelationshipLabels(objs, appLabelKeys)
		})
	})
	Context("When CR is labeled", func() {
		var objs []*unstructured.Unstructured
		var crLabels map[string]string
		const componentCrLabelValue = "component_unit_tests"
		const managedByCrLabelValue = "managed_by_unit_tests"
		const partOfCrLabelValue = "part_of_unit_tests"
		const versionCrLabelValue = "version_of_unit_tests"

		BeforeEach(func() {
			var err error
			renderData := render.MakeRenderData()
			objs, err = render.RenderTemplate(testDataFile, &renderData)
			Expect(err).NotTo(HaveOccurred())

			crLabels = map[string]string{}
			crLabels[names.ComponentLabelKey] = componentCrLabelValue
			crLabels[names.ManagedByLabelKey] = managedByCrLabelValue
			crLabels[names.PartOfLabelKey] = partOfCrLabelValue
			crLabels[names.VersionLabelKey] = versionCrLabelValue
			err = updateObjectsLabels(crLabels, objs)
			Expect(err).NotTo(HaveOccurred())
		})

		It("Should find all labels overridden by CR labels except managed-by that should keep original", func() {
			expectedAppLabelKeys := []checkUnit{
				{
					key:           names.ComponentLabelKey,
					shouldExist:   true,
					expectedValue: componentCrLabelValue,
				},
				{
					key:           names.ManagedByLabelKey,
					shouldExist:   true,
					expectedValue: names.ManagedByLabelDefaultValue,
				},
				{
					key:           names.PartOfLabelKey,
					shouldExist:   true,
					expectedValue: partOfCrLabelValue,
				},
				{
					key:           names.VersionLabelKey,
					shouldExist:   true,
					expectedValue: versionCrLabelValue,
				},
			}

			checkObjectsRelationshipLabels(objs, expectedAppLabelKeys)
		})
	})

	Context("When component opts out of CNAO monitoring label", func() {
		var objs []*unstructured.Unstructured

		BeforeEach(func() {
			var err error
			renderData := render.MakeRenderData()
			objs, err = render.RenderTemplate(testDataFile, &renderData)
			Expect(err).NotTo(HaveOccurred())

			// Simulate KubeMacPool mac-controller-manager object.
			labels := objs[0].GetLabels()
			if labels == nil {
				labels = map[string]string{}
			}
			labels[names.KubemacpoolControlPlaneKey] = names.KubemacpoolMacControllerManagerValue
			objs[0].SetLabels(labels)

			err = updateObjectsLabels(map[string]string{}, objs)
			Expect(err).NotTo(HaveOccurred())
		})

		It("Should opt out KubeMacPool workload from CNAO scraping", func() {
			labels := objs[0].GetLabels()
			Expect(labels).To(HaveKeyWithValue(names.PrometheusLabelKey, names.PrometheusLabelValueFalse))

			templateLabels, found, err := unstructured.NestedStringMap(objs[0].Object, "spec", "template", "metadata", "labels")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(templateLabels).To(HaveKeyWithValue(names.PrometheusLabelKey, names.PrometheusLabelValueFalse))
		})
	})
})

func checkObjectsRelationshipLabels(objs []*unstructured.Unstructured, appLabelKeys []checkUnit) {
	appLabelsNotExists := []checkUnit{
		{
			key:           names.ComponentLabelKey,
			shouldExist:   false,
			expectedValue: "Invalid",
		},
		{
			key:           names.ManagedByLabelKey,
			shouldExist:   false,
			expectedValue: "Invalid",
		},
		{
			key:           names.PartOfLabelKey,
			shouldExist:   false,
			expectedValue: "Invalid",
		},
		{
			key:           names.VersionLabelKey,
			shouldExist:   false,
			expectedValue: "Invalid",
		},
	}

	for _, obj := range objs {
		labels := obj.GetLabels()
		checkLabels(labels, appLabelKeys)

		kind := obj.GetKind()
		templateLabels, _, _ := unstructured.NestedStringMap(obj.Object, "spec", "template", "metadata", "labels")
		if kind == "DaemonSet" || kind == "ReplicaSet" || kind == "Deployment" || kind == "StatefulSet" {
			checkLabels(templateLabels, appLabelKeys)
		} else {
			checkLabels(templateLabels, appLabelsNotExists)
		}
	}
}

func checkLabels(labels map[string]string, units []checkUnit) {
	for _, unit := range units {
		value, found := labels[unit.key]
		Expect(found).To(Equal(unit.shouldExist), fmt.Sprintf("%s exist test", unit.key))
		if unit.shouldExist {
			Expect(value).To(Equal(unit.expectedValue), fmt.Sprintf("%s value test", unit.key))
		}
	}
}
