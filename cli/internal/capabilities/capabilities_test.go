package capabilities

import (
	"testing"

	"github.com/lavieAll/elasticvue/cli/internal/clusterinfo"
)

func capabilitiesFor(version, distribution, flavor string) Capabilities {
	return Build(&clusterinfo.Info{
		Version:      version,
		MajorVersion: string(version[0]),
		Distribution: distribution,
		Flavor:       flavor,
	})
}

func TestVersionMatrix(t *testing.T) {
	cases := []struct {
		version string
		check   func(Capabilities) bool
		label   string
	}{
		{"1.7.6", func(c Capabilities) bool { return !c.Indices.Reindex && c.Indices.MappingTypes && !c.Tasks }, "es 1"},
		{"2.4.6", func(c Capabilities) bool { return c.Indices.Reindex && c.Tasks && c.Search.BoolFilter }, "es 2"},
		{"5.6.16", func(c Capabilities) bool {
			return c.Search.FieldCaps && c.Indices.MappingTypes && !c.Search.TrackTotalHits
		}, "es 5"},
		{"6.8.23", func(c Capabilities) bool {
			return c.Security.Users && c.Search.SQL != nil && c.Search.SQL.Path == "_xpack/sql"
		}, "es 6"},
		{"7.10.2", func(c Capabilities) bool {
			return c.Tools.DataStreams && c.Tools.VotingExclusions && !c.Indices.ExpandWildcardsAll
		}, "es 7"},
		{"8.11.0", func(c Capabilities) bool {
			return c.Indices.ExpandWildcardsAll && c.Search.ESQL != nil && c.DestructiveRequiresNameDefault
		}, "es 8"},
		{"9.0.0", func(c Capabilities) bool { return c.Indices.ExpandWildcardsAll && c.Tools.MaxHeadroom }, "es 9"},
	}
	for _, entry := range cases {
		caps := capabilitiesFor(entry.version, clusterinfo.DistributionElasticsearch, "default")
		if !entry.check(caps) {
			t.Fatalf("%s capabilities are wrong: %+v", entry.label, caps)
		}
	}
}

func TestServerless(t *testing.T) {
	caps := capabilitiesFor("8.11.0", clusterinfo.DistributionElasticsearch, "serverless")
	if !caps.Serverless {
		t.Fatal("expected serverless")
	}
	if caps.Indices.OpenClose || caps.Indices.Forcemerge || caps.Indices.Stats || caps.Tasks || caps.Security.Users {
		t.Fatalf("serverless capabilities must disable unsupported features: %+v", caps)
	}
	if caps.Search.ESQL == nil {
		t.Fatal("serverless supports es|ql")
	}
}

func TestOpenSearchSQL(t *testing.T) {
	caps := capabilitiesFor("2.11.0", clusterinfo.DistributionOpenSearch, "default")
	if caps.Search.SQL == nil || caps.Search.SQL.Path != "_plugins/_sql" {
		t.Fatalf("unexpected sql api: %+v", caps.Search.SQL)
	}
	if caps.Search.ESQL != nil {
		t.Fatal("opensearch must not expose es|ql")
	}
}

func TestOldSecurityPathFlags(t *testing.T) {
	caps := capabilitiesFor("5.6.16", clusterinfo.DistributionElasticsearch, "default")
	if !caps.Security.Available {
		t.Fatal("security should be available on 5.x")
	}
	if caps.Security.RoleApplications {
		t.Fatal("role applications are available from 6.4")
	}
}
