package main

import (
	"context"
	_ "embed"
)

//go:embed lumiqot-artifactdex.service
var artifactScanService []byte

//go:embed lumiqot-artifactdex.timer
var artifactScanTimer []byte

func enableArtifactScan(ctx context.Context) error {
	const timer = "lumiqot-artifactdex.timer"
	if err := registerUnit(ctx, "lumiqot-artifactdex.service", artifactScanService); err != nil {
		return err
	}
	if err := registerUnit(ctx, timer, artifactScanTimer); err != nil {
		return err
	}
	_, err := systemctl(ctx, "enable", "--now", "--", timer)
	return err
}
