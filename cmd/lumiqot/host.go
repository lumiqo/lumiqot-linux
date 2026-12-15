package main

import (
	"context"
	_ "embed"
)

//go:embed lumiqot-host.service
var hostUnitFile []byte

const hostUnit = "lumiqot-host.service"

func hostReady(ctx context.Context, state unitState) (bool, error) {
	return serviceSocketReady(ctx, state, "Host", "lumiqot-host", "lumiqot-host.sock")
}

func startHost(ctx context.Context, armBoot bool) error {
	return startSocketUnit(ctx, hostUnit, hostUnitFile, hostReady, armBoot)
}
