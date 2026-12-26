package main

import "testing"

func TestNetworkOfflineDetail(t *testing.T) {
	if got := networkOfflineDetail(false); got != "WSL にインターネット向けの既定経路がありません。" {
		t.Error(got)
	}
	if got := networkOfflineDetail(true); got != "インターネット向けの既定経路がありません。" {
		t.Error(got)
	}
}
