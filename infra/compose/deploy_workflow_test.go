package compose

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDeployWorkflowBuildsEveryRepositoryOwnedProductionImage(t *testing.T) {
	workflow := readDeploymentFile(t, "../../.github/workflows/deploy.yml")

	required := map[string]string{
		"nano-notebook-nginx":                 "infra/nginx/Dockerfile",
		"nano-notebook-control-plane":         "infra/control-plane/Dockerfile",
		"nano-notebook-worker":                "infra/worker/Dockerfile",
		"nano-notebook-collector":             "infra/collector/Dockerfile",
		"nano-notebook-agent-trace-processor": "infra/agent-trace-processor/Dockerfile",
		"nano-notebook-document-renderer":     "infra/document-renderer/Dockerfile",
		"nano-notebook-web-reader":            "infra/web-reader/Dockerfile",
	}
	if !strings.Contains(workflow, `docker build -f "infra/$1/Dockerfile"`) {
		t.Fatal("deploy workflow does not build images from infra/<service>/Dockerfile")
	}
	built := map[string]bool{}
	for _, line := range strings.Split(workflow, "\n") {
		if _, list, ok := strings.Cut(line, "for service in "); ok {
			list, _, _ = strings.Cut(list, ";")
			for _, service := range strings.Fields(list) {
				built[service] = true
			}
		}
	}
	for repository, dockerfile := range required {
		if !strings.Contains(workflow, repository) {
			t.Errorf("deploy workflow is missing ECR image %s", repository)
		}
		service := strings.TrimPrefix(repository, "nano-notebook-")
		if !built[service] {
			t.Errorf("deploy workflow build loop skips %s", service)
		}
		if _, err := os.Stat("../../" + dockerfile); err != nil {
			t.Errorf("Dockerfile %s: %v", dockerfile, err)
		}
	}
}

func TestDeployWorkflowValidatesBeforeReconcileAndWaitsForHealth(t *testing.T) {
	workflow := readDeploymentFile(t, "../../.github/workflows/deploy.yml")

	if strings.Contains(workflow, "docker compose -f infra/compose/compose.prod.yaml down") {
		t.Fatal("deploy workflow tears down the production stack before reconciliation")
	}
	for _, required := range []string{
		"workflow_dispatch:",
		"NANO_PUBLIC_HOST",
		`docker compose --env-file "$compose_env" -f infra/compose/compose.prod.yaml config --quiet`,
		`docker compose --env-file "$compose_env" -f infra/compose/compose.prod.yaml pull`,
		`docker compose --env-file "$compose_env" -f infra/compose/compose.prod.yaml up -d --remove-orphans --wait`,
		`docker compose --env-file "$compose_env" -f infra/compose/compose.prod.yaml up -d --no-deps --wait`,
		"curl --fail --silent --show-error http://127.0.0.1/health/ready",
		"curl --fail --silent --show-error http://127.0.0.1/version",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("deploy workflow is missing %q", required)
		}
	}
}

func TestDeployWorkflowUsesProductionEnvironmentForComposeInterpolation(t *testing.T) {
	workflow := readDeploymentFile(t, "../../.github/workflows/deploy.yml")
	commandPrefix := `docker compose --env-file "$compose_env" -f infra/compose/compose.prod.yaml`
	if got := strings.Count(workflow, commandPrefix); got < 4 {
		t.Fatalf("production Compose commands using explicit environment file = %d, want at least 4", got)
	}
	if strings.Contains(workflow, "docker compose -f infra/compose/compose.prod.yaml") {
		t.Fatal("deploy workflow contains a production Compose command without the explicit environment file")
	}
}

func TestDeployWorkflowPersistsGrafanaCredentialsWithoutPrintingThem(t *testing.T) {
	workflow := readDeploymentFile(t, "../../.github/workflows/deploy.yml")
	for _, required := range []string{
		"NANO_GRAFANA_ADMIN_USER: ${{ secrets.NANO_GRAFANA_ADMIN_USER }}",
		"NANO_GRAFANA_ADMIN_PASSWORD: ${{ secrets.NANO_GRAFANA_ADMIN_PASSWORD }}",
		`set_env_value NANO_GRAFANA_ADMIN_USER "$NANO_GRAFANA_ADMIN_USER"`,
		`set_env_value NANO_GRAFANA_ADMIN_PASSWORD "$NANO_GRAFANA_ADMIN_PASSWORD"`,
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("deploy workflow is missing Grafana credential handling %q", required)
		}
	}
}

func TestDeployWorkflowCapturesBoundedControlPlaneDiagnosticsOnFailure(t *testing.T) {
	workflow := readDeploymentFile(t, "../../.github/workflows/deploy.yml")
	for _, required := range []string{
		"if ! reconcile; then",
		`docker compose --env-file "$compose_env" -f infra/compose/compose.prod.yaml ps`,
		`docker compose --env-file "$compose_env" -f infra/compose/compose.prod.yaml logs --no-color --tail=200 control-plane`,
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("deploy workflow is missing bounded failure diagnostic %q", required)
		}
	}
}

func TestProductionWebBaseURLUsesThePublicHost(t *testing.T) {
	compose := readDeploymentFile(t, "compose.prod.yaml")
	if !strings.Contains(compose, "NANO_WEB_BASE_URL: http://${NANO_PUBLIC_HOST}") {
		t.Fatal("production web base URL is not derived from NANO_PUBLIC_HOST")
	}
}

func TestProductionEntryServicesExposeHealthChecks(t *testing.T) {
	data, err := os.ReadFile("compose.prod.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var file composeFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}

	controlPlane := file.Services["control-plane"]
	if got := strings.Join(controlPlane.Healthcheck.Test, " "); !strings.Contains(got, "127.0.0.1:8080/health/ready") {
		t.Fatalf("control-plane health check does not cover /health/ready: %q", got)
	}
	worker := file.Services["worker"]
	if got := strings.Join(worker.Healthcheck.Test, " "); !strings.Contains(got, "127.0.0.1:8081/health/ready") {
		t.Fatalf("worker health check does not cover /health/ready: %q", got)
	}
	nginx := file.Services["nginx"]
	if nginx.DependsOn["control-plane"].Condition != "service_healthy" {
		t.Fatalf("nginx starts before control-plane is healthy: %#v", nginx.DependsOn["control-plane"])
	}
	if got := strings.Join(nginx.Healthcheck.Test, " "); !strings.Contains(got, "127.0.0.1/health/ready") {
		t.Fatalf("nginx health check does not cover the public health path: %q", got)
	}
}

func readDeploymentFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestDeployWorkflowStopsOnlyTheHostItStarted(t *testing.T) {
	workflow := readDeploymentFile(t, "../../.github/workflows/deploy.yml")
	for _, required := range []string{
		`aws ec2 start-instances --instance-ids "$INSTANCE_ID"`,
		`echo "started=true" >>"$GITHUB_OUTPUT"`,
		"if: always() && steps.ec2.outputs.started == 'true'",
		`aws ec2 stop-instances --instance-ids "$INSTANCE_ID"`,
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("deploy workflow is missing %q", required)
		}
	}
	if strings.Index(workflow, "name: Start EC2") > strings.Index(workflow, "uses: appleboy/ssh-action") ||
		strings.Index(workflow, "name: Stop EC2") < strings.Index(workflow, "uses: appleboy/ssh-action") {
		t.Error("deploy workflow does not start the host before SSH and stop it after")
	}
}
