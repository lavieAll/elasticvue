package parse

import (
	"encoding/json"
	"testing"
)

func sampleTasks() map[string]any {
	return map[string]any{
		"nodes": map[string]any{
			"node-a": map[string]any{
				"name": "kve-v11-30",
				"tasks": map[string]any{
					"node-a:1": map[string]any{
						"action":                "cluster:monitor/tasks/lists",
						"type":                  "transport",
						"running_time_in_nanos": json.Number("1000"),
						"cancellable":           true,
					},
					"node-a:2": map[string]any{
						"action":                "indices:data/write/reindex",
						"type":                  "transport",
						"description":           "reindex from [a] to [b]",
						"running_time_in_nanos": json.Number("90000000000"),
						"start_time_in_millis":  json.Number("1000"),
						"cancellable":           true,
						"status": map[string]any{
							"total":   json.Number("100"),
							"created": json.Number("40"),
							"updated": json.Number("10"),
						},
					},
					"node-a:2.1": map[string]any{
						"action":                "indices:data/write/bulk",
						"type":                  "direct",
						"parent_task_id":        "node-a:2",
						"running_time_in_nanos": json.Number("1000000000"),
						"cancellable":           false,
					},
				},
			},
		},
	}
}

func TestParseTasks(t *testing.T) {
	tasks := ParseTasks(sampleTasks())
	if len(tasks) != 1 {
		t.Fatalf("expected one top level task, got %d", len(tasks))
	}
	task := tasks[0]
	if task.ID != "node-a:2" || task.Category != "reindex" {
		t.Fatalf("unexpected task %+v", task)
	}
	if task.RunningMs == nil || *task.RunningMs != 90000 {
		t.Fatalf("unexpected running time %+v", task.RunningMs)
	}
	if len(task.Children) != 1 || task.Children[0].ID != "node-a:2.1" {
		t.Fatalf("child task was not attached: %+v", task.Children)
	}
	if task.Progress == nil || *task.Progress != 50 {
		t.Fatalf("unexpected progress %+v", task.Progress)
	}
}

func TestSummarizeTasks(t *testing.T) {
	summary := SummarizeTasks(ParseTasks(sampleTasks()))
	if summary.Running != 1 || summary.Subtasks != 1 {
		t.Fatalf("unexpected summary %+v", summary)
	}
	if summary.LongRunning != 1 {
		t.Fatalf("reindex should be long running: %+v", summary)
	}
	if summary.Background != 1 || summary.BackgroundDone != 50 {
		t.Fatalf("unexpected background stats %+v", summary)
	}
	if summary.Longest == nil || summary.Longest.ID != "node-a:2" {
		t.Fatalf("unexpected longest task %+v", summary.Longest)
	}
	if len(summary.Categories) == 0 || summary.Categories[0].Category != "reindex" {
		t.Fatalf("unexpected categories %+v", summary.Categories)
	}
}

func TestVisibleTasksFiltersMonitor(t *testing.T) {
	tasks := []Task{{ID: "a", Type: "persistent", Category: "cluster"}, {ID: "b", Category: "search"}}
	visible := VisibleTasks(tasks, []string{"persistent"}, nil)
	if len(visible) != 1 || visible[0].ID != "b" {
		t.Fatalf("unexpected visible tasks %+v", visible)
	}
}

func TestTaskCategory(t *testing.T) {
	cases := map[string]string{
		"indices:data/write/delete/byquery": "delete_by_query",
		"cluster:admin/snapshot/create":     "snapshot",
		"indices:data/read/search":          "search",
		"cluster:monitor/health":            "monitor",
	}
	for action, expected := range cases {
		if actual := TaskCategory(action); actual != expected {
			t.Fatalf("TaskCategory(%q) = %q, expected %q", action, actual, expected)
		}
	}
}
