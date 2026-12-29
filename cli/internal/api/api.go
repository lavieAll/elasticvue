package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/es"
)

type API struct {
	Client *es.Client
}

func New(client *es.Client) *API {
	return &API{Client: client}
}

func (a *API) raw(ctx context.Context, method, path string, params url.Values, body []byte) ([]byte, error) {
	data, _, err := a.Client.Do(ctx, method, path, params, body, nil)
	return data, err
}

func (a *API) object(ctx context.Context, method, path string, params url.Values, body any) (map[string]any, error) {
	data, err := a.send(ctx, method, path, params, body)
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return map[string]any{}, nil
	}
	return es.DecodeObject(data)
}

func (a *API) array(ctx context.Context, method, path string, params url.Values, body any) ([]any, error) {
	data, err := a.send(ctx, method, path, params, body)
	if err != nil {
		return nil, err
	}
	var list []any
	if err := es.DecodeJSON(data, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (a *API) any(ctx context.Context, method, path string, params url.Values, body any) (any, error) {
	data, err := a.send(ctx, method, path, params, body)
	if err != nil {
		return nil, err
	}
	return es.DecodeAny(data)
}

func (a *API) send(ctx context.Context, method, path string, params url.Values, body any) ([]byte, error) {
	var payload []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, es.Internalf(err, "cannot encode request body")
		}
		payload = encoded
	}
	return a.raw(ctx, method, path, params, payload)
}

func catParams(columns []string, extra url.Values) url.Values {
	params := url.Values{}
	params.Set("format", "json")
	params.Set("bytes", "b")
	if len(columns) > 0 {
		params.Set("h", strings.Join(columns, ","))
	}
	for key, values := range extra {
		for _, value := range values {
			params.Add(key, value)
		}
	}
	return params
}

func (a *API) Root(ctx context.Context) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "", nil, nil)
}

func (a *API) ClusterHealth(ctx context.Context, waitFor string, timeout string) (map[string]any, error) {
	params := url.Values{}
	if waitFor != "" {
		params.Set("wait_for_status", waitFor)
	}
	if timeout != "" {
		params.Set("timeout", timeout)
	}
	return a.object(ctx, http.MethodGet, "_cluster/health", params, nil)
}

func (a *API) ClusterStats(ctx context.Context, filterPath string) (map[string]any, error) {
	params := url.Values{}
	if filterPath != "" {
		params.Set("filter_path", filterPath)
	}
	return a.object(ctx, http.MethodGet, "_cluster/stats", params, nil)
}

func (a *API) ClusterState(ctx context.Context, metrics string) (map[string]any, error) {
	path := "_cluster/state"
	if metrics != "" {
		path += "/" + metrics
	}
	return a.object(ctx, http.MethodGet, path, nil, nil)
}

func (a *API) PendingTasks(ctx context.Context) ([]any, error) {
	decoded, err := a.object(ctx, http.MethodGet, "_cluster/pending_tasks", nil, nil)
	if err != nil {
		return nil, err
	}
	tasks, _ := decoded["tasks"].([]any)
	return tasks, nil
}

func (a *API) ClusterSettings(ctx context.Context, includeDefaults bool, filterPath string) (map[string]any, error) {
	params := url.Values{}
	if includeDefaults {
		params.Set("include_defaults", "true")
	}
	if filterPath != "" {
		params.Set("filter_path", filterPath)
	}
	return a.object(ctx, http.MethodGet, "_cluster/settings", params, nil)
}

func (a *API) PutClusterSettings(ctx context.Context, body map[string]any) (map[string]any, error) {
	return a.object(ctx, http.MethodPut, "_cluster/settings", nil, body)
}

func (a *API) Reroute(ctx context.Context, body map[string]any, dryRun bool) (map[string]any, error) {
	params := url.Values{}
	if dryRun {
		params.Set("dry_run", "true")
	}
	return a.object(ctx, http.MethodPost, "_cluster/reroute", params, body)
}

func (a *API) VotingExclusions(ctx context.Context, action, nodeIDs string) (map[string]any, error) {
	params := url.Values{}
	if nodeIDs != "" {
		params.Set("node_ids", nodeIDs)
	}
	if action == "clear" {
		params.Set("wait_for_removal", "false")
	}
	return a.object(ctx, http.MethodPost, "_cluster/voting_config_exclusions", params, nil)
}

func (a *API) CatNodes(ctx context.Context, columns []string, extra url.Values) ([]map[string]any, error) {
	params := catParams(columns, extra)
	params.Set("full_id", "true")
	data, err := a.raw(ctx, http.MethodGet, "_cat/nodes", params, nil)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := es.DecodeJSON(data, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *API) NodesInfo(ctx context.Context, nodes string, filterPath string) (map[string]any, error) {
	params := url.Values{}
	if filterPath != "" {
		params.Set("filter_path", filterPath)
	}
	path := "_nodes"
	if nodes != "" {
		path += "/" + url.PathEscape(nodes)
	}
	return a.object(ctx, http.MethodGet, path, params, nil)
}

func (a *API) NodesStats(ctx context.Context, nodes string, metrics string, filterPath string) (map[string]any, error) {
	params := url.Values{}
	if filterPath != "" {
		params.Set("filter_path", filterPath)
	}
	path := "_nodes/stats"
	if nodes != "" {
		path = "_nodes/" + url.PathEscape(nodes) + "/stats"
	}
	if metrics != "" {
		path += "/" + metrics
	}
	return a.object(ctx, http.MethodGet, path, params, nil)
}

func (a *API) CatAllocation(ctx context.Context) ([]map[string]any, error) {
	params := catParams([]string{"node", "shards", "disk.avail", "disk.percent"}, nil)
	data, err := a.raw(ctx, http.MethodGet, "_cat/allocation", params, nil)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := es.DecodeJSON(data, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *API) CatIndices(ctx context.Context, pattern string, columns []string, extra url.Values) ([]map[string]any, error) {
	params := catParams(columns, extra)
	path := "_cat/indices"
	if pattern != "" {
		path += "/" + url.PathEscape(pattern)
	}
	data, err := a.raw(ctx, http.MethodGet, path, params, nil)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := es.DecodeJSON(data, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *API) CatAliases(ctx context.Context, name string) ([]map[string]any, error) {
	params := catParams([]string{"alias", "index", "filter", "routing.index", "routing.search", "is_write_index"}, nil)
	path := "_cat/aliases"
	if name != "" {
		path += "/" + url.PathEscape(name)
	}
	data, err := a.raw(ctx, http.MethodGet, path, params, nil)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := es.DecodeJSON(data, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *API) CatShards(ctx context.Context, index string) ([]map[string]any, error) {
	params := catParams([]string{"index", "shard", "prirep", "state", "node", "docs", "store", "unassigned.reason"}, nil)
	path := "_cat/shards"
	if index != "" {
		path += "/" + url.PathEscape(index)
	}
	data, err := a.raw(ctx, http.MethodGet, path, params, nil)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := es.DecodeJSON(data, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *API) CatTemplates(ctx context.Context, kind string) ([]map[string]any, error) {
	path := "_cat/templates"
	if kind != "" {
		path += "/" + url.PathEscape(kind)
	}
	params := catParams([]string{"name", "index_patterns", "order", "version", "composed_of"}, nil)
	data, err := a.raw(ctx, http.MethodGet, path, params, nil)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := es.DecodeJSON(data, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (a *API) IndexTemplate(ctx context.Context, kind, name string) (map[string]any, error) {
	path := templateBase(kind) + "/" + url.PathEscape(name)
	return a.object(ctx, http.MethodGet, path, nil, nil)
}

func (a *API) DeleteIndexTemplate(ctx context.Context, kind, name string) (map[string]any, error) {
	path := templateBase(kind) + "/" + url.PathEscape(name)
	return a.object(ctx, http.MethodDelete, path, nil, nil)
}

func templateBase(kind string) string {
	switch kind {
	case "legacy":
		return "_template"
	case "component":
		return "_component_template"
	default:
		return "_index_template"
	}
}

func (a *API) DataStreams(ctx context.Context) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "_data_stream", nil, nil)
}

func (a *API) DataStream(ctx context.Context, name string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "_data_stream/"+url.PathEscape(name), nil, nil)
}

func (a *API) IndexSettings(ctx context.Context, index string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, indexPath(index)+"/_settings", nil, nil)
}

func (a *API) PutIndexSettings(ctx context.Context, index string, body map[string]any) (map[string]any, error) {
	return a.object(ctx, http.MethodPut, indexPath(index)+"/_settings", nil, body)
}

func (a *API) IndexMapping(ctx context.Context, index string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, indexPath(index)+"/_mapping", nil, nil)
}

func (a *API) IndexStats(ctx context.Context, index string, metrics string) (map[string]any, error) {
	path := indexPath(index) + "/_stats"
	if metrics != "" {
		path += "/" + metrics
	}
	return a.object(ctx, http.MethodGet, path, nil, nil)
}

func (a *API) FieldCaps(ctx context.Context, index string, fields []string) (map[string]any, error) {
	params := url.Values{}
	params.Set("fields", "*")
	if len(fields) > 0 {
		params.Set("fields", strings.Join(fields, ","))
	}
	return a.object(ctx, http.MethodGet, indexPath(index)+"/_field_caps", params, nil)
}

func (a *API) CreateIndex(ctx context.Context, index string, body map[string]any) (map[string]any, error) {
	return a.object(ctx, http.MethodPut, url.PathEscape(index), nil, body)
}

func (a *API) DeleteIndex(ctx context.Context, index string, extra url.Values) (map[string]any, error) {
	return a.object(ctx, http.MethodDelete, indexPathWithPattern(index), extra, nil)
}

func (a *API) OpenIndex(ctx context.Context, index string) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, indexPath(index)+"/_open", nil, nil)
}

func (a *API) CloseIndex(ctx context.Context, index string) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, indexPath(index)+"/_close", nil, nil)
}

func (a *API) IndexMaintenance(ctx context.Context, index, action string, params url.Values) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, indexPath(index)+"/"+action, params, nil)
}

func (a *API) UpdateAliases(ctx context.Context, body map[string]any) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, "_aliases", nil, body)
}

func (a *API) Reindex(ctx context.Context, body map[string]any, waitForCompletion bool) (map[string]any, error) {
	params := url.Values{}
	params.Set("wait_for_completion", boolString(waitForCompletion))
	return a.object(ctx, http.MethodPost, "_reindex", params, body)
}

func (a *API) CloneIndex(ctx context.Context, source, target string, body map[string]any) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, indexPath(source)+"/_clone/"+url.PathEscape(target), nil, body)
}

func (a *API) Search(ctx context.Context, index string, body map[string]any, params url.Values) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, indexPath(index)+"/_search", params, body)
}

func (a *API) Scroll(ctx context.Context, scrollID, keepAlive string) (map[string]any, error) {
	params := url.Values{}
	params.Set("scroll", keepAlive)
	return a.object(ctx, http.MethodPost, "_search/scroll", params, map[string]any{"scroll_id": scrollID})
}

func (a *API) ClearScroll(ctx context.Context, scrollID string) error {
	_, err := a.raw(ctx, http.MethodDelete, "_search/scroll", nil, []byte(`{"scroll_id":["`+scrollID+`"]}`))
	return err
}

func (a *API) SearchHistogram(ctx context.Context, index string, body map[string]any) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, indexPath(index)+"/_search", nil, body)
}

func (a *API) DocGet(ctx context.Context, index, id, routing string) (map[string]any, error) {
	params := url.Values{}
	if routing != "" {
		params.Set("routing", routing)
	}
	return a.object(ctx, http.MethodGet, indexPath(index)+"/_doc/"+url.PathEscape(id), params, nil)
}

func (a *API) DocPut(ctx context.Context, index, id string, body map[string]any, refresh string) (map[string]any, error) {
	params := url.Values{}
	if refresh != "" {
		params.Set("refresh", refresh)
	}
	return a.object(ctx, http.MethodPut, indexPath(index)+"/_doc/"+url.PathEscape(id), params, body)
}

func (a *API) DocIndex(ctx context.Context, index string, body map[string]any, refresh string) (map[string]any, error) {
	params := url.Values{}
	if refresh != "" {
		params.Set("refresh", refresh)
	}
	return a.object(ctx, http.MethodPost, indexPath(index)+"/_doc", params, body)
}

func (a *API) DocUpdate(ctx context.Context, index, id string, body map[string]any, refresh string) (map[string]any, error) {
	params := url.Values{}
	if refresh != "" {
		params.Set("refresh", refresh)
	}
	return a.object(ctx, http.MethodPost, indexPath(index)+"/_update/"+url.PathEscape(id), params, body)
}

func (a *API) DocDelete(ctx context.Context, index, id string, refresh string) (map[string]any, error) {
	params := url.Values{}
	if refresh != "" {
		params.Set("refresh", refresh)
	}
	return a.object(ctx, http.MethodDelete, indexPath(index)+"/_doc/"+url.PathEscape(id), params, nil)
}

func (a *API) Bulk(ctx context.Context, body []byte, refresh string) (map[string]any, error) {
	params := url.Values{}
	if refresh != "" {
		params.Set("refresh", refresh)
	}
	data, err := a.raw(ctx, http.MethodPost, "_bulk", params, body)
	if err != nil {
		return nil, err
	}
	return es.DecodeObject(data)
}

func (a *API) DeleteByQuery(ctx context.Context, index string, body map[string]any, refresh string) (map[string]any, error) {
	params := url.Values{}
	if refresh != "" {
		params.Set("refresh", refresh)
	}
	return a.object(ctx, http.MethodPost, indexPath(index)+"/_delete_by_query", params, body)
}

func (a *API) Tasks(ctx context.Context, detailed bool, filterPath string, actions string) (map[string]any, error) {
	params := url.Values{}
	if detailed {
		params.Set("detailed", "true")
	}
	if filterPath != "" {
		params.Set("filter_path", filterPath)
	}
	if actions != "" {
		params.Set("actions", actions)
	}
	return a.object(ctx, http.MethodGet, "_tasks", params, nil)
}

func (a *API) Task(ctx context.Context, taskID string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "_tasks/"+taskID, nil, nil)
}

func (a *API) CancelTask(ctx context.Context, taskID string) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, "_tasks/"+taskID+"/_cancel", nil, nil)
}

func (a *API) Recovery(ctx context.Context, index string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, indexPath(index)+"/_recovery", nil, nil)
}

func (a *API) AllocationExplain(ctx context.Context, body map[string]any, params url.Values) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, "_cluster/allocation/explain", params, body)
}

func (a *API) Repositories(ctx context.Context) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "_snapshot", nil, nil)
}

func (a *API) Repository(ctx context.Context, name string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "_snapshot/"+url.PathEscape(name), nil, nil)
}

func (a *API) CreateRepository(ctx context.Context, name string, body map[string]any, verify bool) (map[string]any, error) {
	params := url.Values{}
	if verify {
		params.Set("verify", "true")
	}
	return a.object(ctx, http.MethodPut, "_snapshot/"+url.PathEscape(name), params, body)
}

func (a *API) DeleteRepository(ctx context.Context, name string) (map[string]any, error) {
	return a.object(ctx, http.MethodDelete, "_snapshot/"+url.PathEscape(name), nil, nil)
}

func (a *API) VerifyRepository(ctx context.Context, name string) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, "_snapshot/"+url.PathEscape(name)+"/_verify", nil, nil)
}

func (a *API) Snapshots(ctx context.Context, repository string) (map[string]any, error) {
	path := "_snapshot"
	if repository != "" {
		path += "/" + url.PathEscape(repository)
	}
	path += "/_all"
	return a.object(ctx, http.MethodGet, path, nil, nil)
}

func (a *API) Snapshot(ctx context.Context, repository, snapshot string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "_snapshot/"+url.PathEscape(repository)+"/"+url.PathEscape(snapshot), nil, nil)
}

func (a *API) CreateSnapshot(ctx context.Context, repository, snapshot string, body map[string]any, waitForCompletion bool) (map[string]any, error) {
	params := url.Values{}
	params.Set("wait_for_completion", boolString(waitForCompletion))
	return a.object(ctx, http.MethodPut, "_snapshot/"+url.PathEscape(repository)+"/"+url.PathEscape(snapshot), params, body)
}

func (a *API) DeleteSnapshot(ctx context.Context, repository, snapshot string) (map[string]any, error) {
	return a.object(ctx, http.MethodDelete, "_snapshot/"+url.PathEscape(repository)+"/"+url.PathEscape(snapshot), nil, nil)
}

func (a *API) RestoreSnapshot(ctx context.Context, repository, snapshot string, body map[string]any, waitForCompletion bool) (map[string]any, error) {
	params := url.Values{}
	params.Set("wait_for_completion", boolString(waitForCompletion))
	return a.object(ctx, http.MethodPost, "_snapshot/"+url.PathEscape(repository)+"/"+url.PathEscape(snapshot)+"/_restore", params, body)
}

func (a *API) SnapshotStatus(ctx context.Context, repository string) (map[string]any, error) {
	path := "_snapshot"
	if repository != "" {
		path += "/" + url.PathEscape(repository)
	}
	return a.object(ctx, http.MethodGet, path+"/_status", nil, nil)
}

func (a *API) SLMPolicies(ctx context.Context) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "_slm/policy", nil, nil)
}

func (a *API) SLMPolicy(ctx context.Context, name string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, "_slm/policy/"+url.PathEscape(name), nil, nil)
}

func (a *API) PutSLMPolicy(ctx context.Context, name string, body map[string]any) (map[string]any, error) {
	return a.object(ctx, http.MethodPut, "_slm/policy/"+url.PathEscape(name), nil, body)
}

func (a *API) DeleteSLMPolicy(ctx context.Context, name string) (map[string]any, error) {
	return a.object(ctx, http.MethodDelete, "_slm/policy/"+url.PathEscape(name), nil, nil)
}

func (a *API) ExecuteSLMPolicy(ctx context.Context, name string) (map[string]any, error) {
	return a.object(ctx, http.MethodPost, "_slm/policy/"+url.PathEscape(name)+"/_execute", nil, nil)
}

func (a *API) Security(ctx context.Context, base, resource string, body any) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, base+"/"+resource, nil, body)
}

func (a *API) SecurityRequest(ctx context.Context, method, base, resource string, body any) (map[string]any, error) {
	return a.object(ctx, method, base+"/"+resource, nil, body)
}

func (a *API) WhoAmI(ctx context.Context, base string) (map[string]any, error) {
	return a.object(ctx, http.MethodGet, base+"/_authenticate", nil, nil)
}

func (a *API) SQL(ctx context.Context, path string, format string, query string, params url.Values, body map[string]any) (map[string]any, error) {
	if params == nil {
		params = url.Values{}
	}
	if format != "" {
		params.Set("format", format)
	}
	if body == nil {
		body = map[string]any{"query": query}
	}
	return a.object(ctx, http.MethodPost, path, params, body)
}

func (a *API) Raw(ctx context.Context, method, path string, params url.Values, body []byte) ([]byte, error) {
	return a.raw(ctx, method, path, params, body)
}

func indexPath(index string) string {
	if index == "" {
		return "_all"
	}
	return index
}

func indexPathWithPattern(pattern string) string {
	if pattern == "" {
		return "_all"
	}
	segments := strings.Split(pattern, ",")
	escaped := make([]string, 0, len(segments))
	for _, segment := range segments {
		escaped = append(escaped, url.PathEscape(segment))
	}
	return strings.Join(escaped, ",")
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
