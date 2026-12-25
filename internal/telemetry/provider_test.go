package telemetry

import "testing"

func TestBuildResourceIncludesInstanceAndEnvironment(t *testing.T) {
	res := BuildResource("agentscope-runtime")
	attrs := make(map[string]string)
	for _, kv := range res.Attributes() {
		attrs[string(kv.Key)] = kv.Value.AsString()
	}
	if attrs["service.name"] != "agentscope-runtime" {
		t.Fatalf("unexpected service.name: %q", attrs["service.name"])
	}
	if attrs["service.instance.id"] == "" || attrs["service.instance.id"] != InstanceID() {
		t.Fatalf("missing or inconsistent service.instance.id: %q", attrs["service.instance.id"])
	}
	if attrs["deployment.environment.name"] == "" || attrs["deployment.environment.name"] != DeploymentEnv() {
		t.Fatalf("missing deployment.environment.name: %q", attrs["deployment.environment.name"])
	}
}
