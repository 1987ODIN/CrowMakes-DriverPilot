package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestReadOnlyWindows(t *testing.T) {
	if os.Getenv("DRIVERPILOT_CHECK_WINDOWS") != "1" {
		t.Skip("opcional")
	}
	ctx := context.Background()
	inv, err := inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Build <= 0 || len(inv.Devices) == 0 || !strings.Contains(inv.OS, "Windows") {
		t.Fatal("Windows inventory invalid")
	}
	if _, err = volumes(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = powershell(ctx, "[void][scriptblock]::Create($env:CROWMAKES_VERIFY_FILE)", signPS); err != nil {
		t.Fatal(err)
	}
}
