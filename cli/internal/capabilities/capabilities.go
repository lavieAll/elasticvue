package capabilities

import (
	"github.com/lavieAll/elasticvue/cli/internal/clusterinfo"
	"github.com/lavieAll/elasticvue/cli/internal/util"
)

type SqlAPI struct {
	Path   string            `json:"path" yaml:"path"`
	Format string            `json:"format" yaml:"format"`
	Params map[string]string `json:"params,omitempty" yaml:"params,omitempty"`
}

type Security struct {
	Available            bool `json:"available" yaml:"available"`
	Users                bool `json:"users" yaml:"users"`
	UserEnabledInBody    bool `json:"userEnabledInBody" yaml:"userEnabledInBody"`
	RoleApplications     bool `json:"roleApplications" yaml:"roleApplications"`
	AllowRestrictedIndex bool `json:"allowRestrictedIndices" yaml:"allowRestrictedIndices"`
	RoleDescription      bool `json:"roleDescription" yaml:"roleDescription"`
}

type Snapshots struct {
	SLM              bool `json:"slm" yaml:"slm"`
	RepositoryVerify bool `json:"repositoryVerify" yaml:"repositoryVerify"`
}

type Indices struct {
	ExpandWildcardsAll  bool `json:"expandWildcardsAll" yaml:"expandWildcardsAll"`
	MappingTypes        bool `json:"mappingTypes" yaml:"mappingTypes"`
	Forcemerge          bool `json:"forcemerge" yaml:"forcemerge"`
	Reindex             bool `json:"reindex" yaml:"reindex"`
	Clone               bool `json:"clone" yaml:"clone"`
	OpenClose           bool `json:"openClose" yaml:"openClose"`
	Stats               bool `json:"stats" yaml:"stats"`
	Flush               bool `json:"flush" yaml:"flush"`
	ClearCache          bool `json:"clearCache" yaml:"clearCache"`
	DeleteByQuery       bool `json:"deleteByQuery" yaml:"deleteByQuery"`
	ComposableTemplates bool `json:"composableTemplates" yaml:"composableTemplates"`
}

type Nodes struct {
	Shards bool `json:"shards" yaml:"shards"`
}

type Search struct {
	BoolFilter        bool    `json:"boolFilter" yaml:"boolFilter"`
	TerminateAfter    bool    `json:"terminateAfter" yaml:"terminateAfter"`
	StringFieldType   bool    `json:"stringFieldType" yaml:"stringFieldType"`
	TypeColumn        bool    `json:"typeColumn" yaml:"typeColumn"`
	SortableID        bool    `json:"sortableId" yaml:"sortableId"`
	TrackTotalHits    bool    `json:"trackTotalHits" yaml:"trackTotalHits"`
	UnmappedType      bool    `json:"unmappedType" yaml:"unmappedType"`
	FieldCaps         bool    `json:"fieldCaps" yaml:"fieldCaps"`
	FieldCapsUnmapped bool    `json:"fieldCapsUnmapped" yaml:"fieldCapsUnmapped"`
	FixedInterval     bool    `json:"fixedInterval" yaml:"fixedInterval"`
	ResolveIndex      bool    `json:"resolveIndex" yaml:"resolveIndex"`
	SQL               *SqlAPI `json:"sql" yaml:"sql"`
	ESQL              *SqlAPI `json:"esql" yaml:"esql"`
}

type Tools struct {
	AllocationExplain          bool `json:"allocationExplain" yaml:"allocationExplain"`
	RetryFailed                bool `json:"retryFailed" yaml:"retryFailed"`
	SettingsReset              bool `json:"settingsReset" yaml:"settingsReset"`
	FloodStage                 bool `json:"floodStage" yaml:"floodStage"`
	ClusterReadOnlyAllowDelete bool `json:"clusterReadOnlyAllowDelete" yaml:"clusterReadOnlyAllowDelete"`
	VotingExclusions           bool `json:"votingExclusions" yaml:"votingExclusions"`
	DataStreams                bool `json:"dataStreams" yaml:"dataStreams"`
	MaxHeadroom                bool `json:"maxHeadroom" yaml:"maxHeadroom"`
}

type Capabilities struct {
	Version                        string    `json:"version" yaml:"version"`
	Elasticsearch                  bool      `json:"elasticsearch" yaml:"elasticsearch"`
	Supported                      bool      `json:"supported" yaml:"supported"`
	Serverless                     bool      `json:"serverless" yaml:"serverless"`
	Security                       Security  `json:"security" yaml:"security"`
	Snapshots                      Snapshots `json:"snapshots" yaml:"snapshots"`
	Indices                        Indices   `json:"indices" yaml:"indices"`
	Nodes                          Nodes     `json:"nodes" yaml:"nodes"`
	Search                         Search    `json:"search" yaml:"search"`
	Tasks                          bool      `json:"tasks" yaml:"tasks"`
	DestructiveRequiresNameDefault bool      `json:"destructiveRequiresNameDefault" yaml:"destructiveRequiresNameDefault"`
	Tools                          Tools     `json:"tools" yaml:"tools"`
}

func sqlAPI(version string, elasticsearch bool) *SqlAPI {
	if !elasticsearch {
		return &SqlAPI{Path: "_plugins/_sql", Format: "jdbc"}
	}
	params := map[string]string{}
	if util.VersionAtLeast(version, "6.8.0") {
		params["field_multi_value_leniency"] = "true"
	}
	if util.VersionAtLeast(version, "7.0.0") {
		return &SqlAPI{Path: "_sql", Format: "json", Params: params}
	}
	if util.VersionAtLeast(version, "6.3.0") {
		return &SqlAPI{Path: "_xpack/sql", Format: "json", Params: params}
	}
	return nil
}

func esqlAPI(version string, elasticsearch bool) *SqlAPI {
	if elasticsearch && util.VersionAtLeast(version, "8.11.0") {
		return &SqlAPI{Path: "_query", Format: "json"}
	}
	return nil
}

func Build(info *clusterinfo.Info) Capabilities {
	version := ""
	distribution := ""
	flavor := ""
	elasticsearch := true
	if info != nil {
		distribution = info.Distribution
		version = clusterinfo.CompatibleVersion(*info)
		flavor = info.Flavor
		elasticsearch = !clusterinfo.IsOpenSearch(distribution)
	}

	major := util.MajorVersion(version)
	majorAtLeast := func(required int) bool { return major >= required }
	atLeast := func(required string) bool { return util.VersionAtLeast(version, required) }
	atLeastOrUnknown := func(required string) bool { return version == "" || atLeast(required) }
	serverless := flavor == "serverless"

	return Capabilities{
		Version:       version,
		Elasticsearch: elasticsearch,
		Supported:     info == nil || clusterinfo.IsSupportedDistribution(distribution),
		Serverless:    serverless,
		Security: Security{
			Available:            elasticsearch && (version == "" || majorAtLeast(5)),
			Users:                !serverless,
			UserEnabledInBody:    majorAtLeast(6),
			RoleApplications:     atLeast("6.4.0"),
			AllowRestrictedIndex: atLeast("6.7.0"),
			RoleDescription:      atLeast("8.15.0"),
		},
		Snapshots: Snapshots{
			SLM:              elasticsearch && atLeast("7.4.0"),
			RepositoryVerify: atLeast("1.4.0"),
		},
		Indices: Indices{
			ExpandWildcardsAll:  majorAtLeast(8),
			MappingTypes:        !majorAtLeast(7),
			Forcemerge:          majorAtLeast(2) && !serverless,
			Reindex:             majorAtLeast(2),
			Clone:               majorAtLeast(7) && !serverless,
			OpenClose:           !serverless,
			Stats:               !serverless,
			Flush:               !serverless,
			ClearCache:          !serverless,
			DeleteByQuery:       majorAtLeast(5),
			ComposableTemplates: atLeastOrUnknown("7.8.0"),
		},
		Nodes: Nodes{Shards: majorAtLeast(8)},
		Search: Search{
			BoolFilter:        majorAtLeast(2),
			TerminateAfter:    majorAtLeast(2),
			StringFieldType:   !majorAtLeast(5),
			TypeColumn:        majorAtLeast(1) && !majorAtLeast(7),
			SortableID:        majorAtLeast(1) && !majorAtLeast(8) && major != 5,
			TrackTotalHits:    majorAtLeast(7),
			UnmappedType:      atLeast("1.4.0"),
			FieldCaps:         atLeast("5.0.0"),
			FieldCapsUnmapped: atLeast("7.2.0"),
			FixedInterval:     atLeast("7.2.0"),
			ResolveIndex:      atLeast("7.9.0"),
			SQL:               sqlAPI(version, elasticsearch),
			ESQL:              esqlAPI(version, elasticsearch),
		},
		Tasks:                          atLeast("2.3.0") && !serverless,
		DestructiveRequiresNameDefault: majorAtLeast(8),
		Tools: Tools{
			AllocationExplain:          atLeastOrUnknown("5.0.0"),
			RetryFailed:                atLeastOrUnknown("5.0.0"),
			SettingsReset:              atLeastOrUnknown("5.0.0"),
			FloodStage:                 atLeastOrUnknown("6.0.0"),
			ClusterReadOnlyAllowDelete: atLeastOrUnknown("6.0.0"),
			VotingExclusions:           atLeastOrUnknown("7.8.0"),
			DataStreams:                atLeastOrUnknown("7.9.0"),
			MaxHeadroom:                atLeastOrUnknown("8.5.0"),
		},
	}
}
