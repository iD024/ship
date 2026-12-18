package mcp

import "testing"

func TestM36RecordAdvertisesFile(t *testing.T) {
	for _, tl := range tools() {
		if tl["name"] != "ship_record" {
			continue
		}
		if _, ok := tl["inputSchema"].(obj)["properties"].(obj)["file"]; !ok {
			t.Fatal("ship_record has no file property")
		}
		if n := schemaSizes(t)["ship_record"]; n > 4200 {
			t.Fatalf("ship_record is %d bytes, want <= 4200", n)
		}
		return
	}
	t.Fatal("no ship_record tool")
}
