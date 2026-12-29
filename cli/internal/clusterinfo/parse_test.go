package clusterinfo

import "testing"

func TestParseElasticsearch(t *testing.T) {
	body := map[string]any{
		"cluster_name": "es-cluster",
		"version": map[string]any{
			"number":       "7.10.2",
			"build_flavor": "default",
		},
	}
	info := Parse(body)
	if info.ClusterName != "es-cluster" || info.Version != "7.10.2" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if info.Distribution != DistributionElasticsearch || info.MajorVersion != "7" {
		t.Fatalf("unexpected distribution: %+v", info)
	}
	if !IsSupportedVersion(info) {
		t.Fatal("7.10.2 must be supported")
	}
}

func TestParseOldVersionWithoutVersionObject(t *testing.T) {
	info := Parse(map[string]any{"cluster_name": "old", "version": "1.7.6"})
	if info.Version != "1.7.6" {
		t.Fatalf("unexpected version %q", info.Version)
	}
	if info.Distribution != DistributionUnknown {
		t.Fatalf("expected unknown distribution, got %q", info.Distribution)
	}
	if !IsSupportedDistribution(info.Distribution) {
		t.Fatal("unknown distributions must be tolerated")
	}
}

func TestParseOpenSearch(t *testing.T) {
	body := map[string]any{
		"cluster_name": "os",
		"version": map[string]any{
			"number":       "2.11.0",
			"distribution": "opensearch",
		},
	}
	info := Parse(body)
	if info.Distribution != DistributionOpenSearch {
		t.Fatalf("unexpected distribution %q", info.Distribution)
	}
	if CompatibleVersion(info) != OpenSearchElasticsearchVersion {
		t.Fatalf("unexpected compatible version %q", CompatibleVersion(info))
	}
	if ProductName(info.Distribution) != "OpenSearch" {
		t.Fatal("unexpected product name")
	}
}

func TestParseServerless(t *testing.T) {
	body := map[string]any{
		"version": map[string]any{
			"number":       "8.11.0",
			"build_flavor": "serverless",
		},
	}
	info := Parse(body)
	if info.Flavor != "serverless" {
		t.Fatalf("expected serverless flavor, got %q", info.Flavor)
	}
}

func TestUnsupportedVersion(t *testing.T) {
	info := Info{Version: "0.90.0", MajorVersion: "0", Distribution: DistributionElasticsearch}
	if IsSupportedVersion(info) {
		t.Fatal("0.90.0 must not be reported as supported")
	}
}
