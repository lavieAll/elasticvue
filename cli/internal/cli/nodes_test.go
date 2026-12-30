package cli

import (
	"strings"
	"testing"

	"github.com/lavieAll/elasticvue/cli/internal/parse"
)

func nodeRows() []parse.NodeRow {
	return []parse.NodeRow{
		{Name: "kve-v11-30", IP: "192.168.23.30"},
		{Name: "kve-v11-36", IP: "192.168.23.36"},
		{Name: "kve-v11-39", IP: "192.168.23.39"},
	}
}

func TestFilterNodeRows(t *testing.T) {
	rows := nodeRows()
	match := filterNodeRows(rows, "v11-36")
	if len(match) != 1 || match[0].Name != "kve-v11-36" {
		t.Fatalf("name filter failed: %+v", match)
	}
	byIP := filterNodeRows(rows, "192.168.23.39")
	if len(byIP) != 1 || byIP[0].Name != "kve-v11-39" {
		t.Fatalf("ip filter failed: %+v", byIP)
	}
	if len(filterNodeRows(rows, "KVE-V11")) != 3 {
		t.Fatal("filter must be case insensitive")
	}
	if len(filterNodeRows(rows, "missing")) != 0 {
		t.Fatal("unknown filter must not match")
	}
	if len(filterNodeRows(rows, "")) != 3 {
		t.Fatal("empty filter must return all nodes")
	}
}

func TestNodeNamesSorted(t *testing.T) {
	names := nodeNames(nodeRows())
	expected := "kve-v11-30,kve-v11-36,kve-v11-39"
	if strings.Join(names, ",") != expected {
		t.Fatalf("unexpected node names %v", names)
	}
}
