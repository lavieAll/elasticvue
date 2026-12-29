package parse

import (
	"sort"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/util"
)

const LongRunningMs = 60_000

type Task struct {
	ID            string   `json:"id"`
	Node          string   `json:"node"`
	Action        string   `json:"action"`
	Type          string   `json:"type"`
	Category      string   `json:"category"`
	Description   string   `json:"description"`
	StartTime     *int64   `json:"startTime"`
	RunningMs     *int64   `json:"runningMs"`
	Cancellable   bool     `json:"cancellable"`
	Cancelled     bool     `json:"cancelled"`
	ParentID      *string  `json:"parentId"`
	Progress      *float64 `json:"progress"`
	ProgressDone  *int64   `json:"progressDone"`
	ProgressTotal *int64   `json:"progressTotal"`
	Children      []Task   `json:"children"`
}

var categoryPrefixes = []struct {
	prefix   string
	category string
}{
	{"indices:data/write/reindex", "reindex"},
	{"indices:data/write/update/byquery", "update_by_query"},
	{"indices:data/write/delete/byquery", "delete_by_query"},
	{"indices:admin/forcemerge", "forcemerge"},
	{"cluster:admin/snapshot", "snapshot"},
	{"indices:data/read/", "search"},
	{"indices:data/write/", "write"},
	{"indices:", "indices"},
	{"cluster:monitor/", "monitor"},
	{"cluster:", "cluster"},
}

var BackgroundCategories = []string{"reindex", "update_by_query", "delete_by_query", "forcemerge", "snapshot"}

func TaskCategory(action string) string {
	for _, entry := range categoryPrefixes {
		if strings.HasPrefix(action, entry.prefix) {
			return entry.category
		}
	}
	return "other"
}

var progressFields = []string{"created", "updated", "deleted", "noops", "version_conflicts"}

func parseProgress(task map[string]any) (*float64, *int64, *int64) {
	status, ok := task["status"].(map[string]any)
	if !ok {
		return nil, nil, nil
	}
	total, ok := util.AnyToInt64(status["total"])
	if !ok || total <= 0 {
		return nil, nil, nil
	}
	var done int64
	for _, field := range progressFields {
		value, _ := util.AnyToInt64(status[field])
		done += value
	}
	percent := float64(done) / float64(total) * 100
	if percent > 100 {
		percent = 100
	}
	clamped := done
	if clamped > total {
		clamped = total
	}
	return &percent, &clamped, &total
}

func ParseTasks(body map[string]any) []Task {
	nodes := AsMap(body["nodes"])
	all := []Task{}
	ids := map[string]bool{}
	for nodeID, rawNode := range nodes {
		node := AsMap(rawNode)
		nodeName := util.StringValue(node["name"])
		if nodeName == "" {
			nodeName = nodeID
		}
		tasks := AsMap(node["tasks"])
		for taskID, rawTask := range tasks {
			task := AsMap(rawTask)
			action := util.StringValue(task["action"])
			if strings.HasPrefix(action, "cluster:monitor/tasks/lists") {
				continue
			}
			entry := Task{
				ID:          taskID,
				Node:        nodeName,
				Action:      action,
				Type:        util.StringValue(task["type"]),
				Category:    TaskCategory(action),
				Description: util.StringValue(task["description"]),
				Cancellable: BoolField(task, "cancellable"),
				Cancelled:   BoolField(task, "cancelled"),
				Children:    []Task{},
			}
			if start, ok := util.AnyToInt64(task["start_time_in_millis"]); ok {
				entry.StartTime = &start
			}
			if nanos, ok := util.AnyToInt64(task["running_time_in_nanos"]); ok {
				ms := nanos / 1_000_000
				entry.RunningMs = &ms
			}
			if parent := util.StringValue(task["parent_task_id"]); parent != "" {
				entry.ParentID = &parent
			}
			entry.Progress, entry.ProgressDone, entry.ProgressTotal = parseProgress(task)
			all = append(all, entry)
			ids[taskID] = true
		}
	}

	topLevel := []Task{}
	for index := range all {
		task := all[index]
		if task.ParentID != nil && ids[*task.ParentID] {
			continue
		}
		topLevel = append(topLevel, task)
	}

	var collectChildren func(id string) []Task
	collectChildren = func(id string) []Task {
		children := []Task{}
		for index := range all {
			task := all[index]
			if task.ParentID != nil && *task.ParentID == id {
				children = append(children, task)
				children = append(children, collectChildren(task.ID)...)
			}
		}
		return children
	}

	for index := range topLevel {
		topLevel[index].Children = collectChildren(topLevel[index].ID)
		sort.Slice(topLevel[index].Children, func(a, b int) bool {
			return runningValue(topLevel[index].Children[b].RunningMs) > runningValue(topLevel[index].Children[a].RunningMs)
		})
		if topLevel[index].ProgressTotal == nil {
			var total, done int64
			for _, child := range topLevel[index].Children {
				if child.Category != topLevel[index].Category || child.ProgressTotal == nil {
					continue
				}
				total += *child.ProgressTotal
				if child.ProgressDone != nil {
					done += *child.ProgressDone
				}
			}
			if total > 0 {
				percent := float64(done) / float64(total) * 100
				if percent > 100 {
					percent = 100
				}
				topLevel[index].Progress = &percent
				topLevel[index].ProgressDone = &done
				topLevel[index].ProgressTotal = &total
			}
		}
	}

	sort.Slice(topLevel, func(a, b int) bool {
		return runningValue(topLevel[b].RunningMs) > runningValue(topLevel[a].RunningMs)
	})
	return topLevel
}

func runningValue(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

type TaskCategoryCount struct {
	Category string `json:"category"`
	Count    int    `json:"count"`
}

type TasksSummary struct {
	Running           int                 `json:"running"`
	Subtasks          int                 `json:"subtasks"`
	Categories        []TaskCategoryCount `json:"categories"`
	Longest           *Task               `json:"longest"`
	LongRunning       int                 `json:"longRunning"`
	Background        int                 `json:"background"`
	BackgroundDone    int64               `json:"backgroundDone"`
	BackgroundTotal   int64               `json:"backgroundTotal"`
	BackgroundPercent *float64            `json:"backgroundPercent"`
	Searches          int                 `json:"searches"`
	SlowestSearch     *Task               `json:"slowestSearch"`
}

func countSubtasks(tasks []Task) int {
	total := 0
	for _, task := range tasks {
		total += len(task.Children)
		total += countSubtasks(task.Children)
	}
	return total
}

func longestOf(tasks []Task) *Task {
	var longest *Task
	for index := range tasks {
		if longest == nil || runningValue(tasks[index].RunningMs) > runningValue(longest.RunningMs) {
			longest = &tasks[index]
		}
	}
	return longest
}

func SummarizeTasks(tasks []Task) TasksSummary {
	summary := TasksSummary{Categories: []TaskCategoryCount{}}
	categories := map[string]int{}
	var backgroundDone, backgroundTotal int64
	backgroundCount := 0
	searchCount := 0
	searches := []Task{}

	for _, task := range tasks {
		categories[task.Category]++
		if runningValue(task.RunningMs) >= LongRunningMs {
			summary.LongRunning++
		}
		if containsString(BackgroundCategories, task.Category) {
			backgroundCount++
			if task.ProgressTotal != nil {
				backgroundTotal += *task.ProgressTotal
				if task.ProgressDone != nil {
					backgroundDone += *task.ProgressDone
				}
			}
		}
		if task.Category == "search" {
			searchCount++
			searches = append(searches, task)
		}
	}

	for category, count := range categories {
		summary.Categories = append(summary.Categories, TaskCategoryCount{Category: category, Count: count})
	}
	sort.Slice(summary.Categories, func(a, b int) bool {
		if summary.Categories[a].Count != summary.Categories[b].Count {
			return summary.Categories[a].Count > summary.Categories[b].Count
		}
		return summary.Categories[a].Category < summary.Categories[b].Category
	})

	summary.Running = len(tasks)
	summary.Subtasks = countSubtasks(tasks)
	summary.Longest = longestOf(tasks)
	summary.Background = backgroundCount
	summary.BackgroundDone = backgroundDone
	summary.BackgroundTotal = backgroundTotal
	if backgroundTotal > 0 {
		percent := float64(backgroundDone) / float64(backgroundTotal) * 100
		summary.BackgroundPercent = &percent
	}
	summary.Searches = searchCount
	summary.SlowestSearch = longestOf(searches)
	return summary
}

func VisibleTasks(tasks []Task, hiddenTypes, hiddenCategories []string) []Task {
	visible := []Task{}
	for _, task := range tasks {
		if containsString(hiddenTypes, task.Type) || containsString(hiddenCategories, task.Category) {
			continue
		}
		visible = append(visible, task)
	}
	return visible
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
