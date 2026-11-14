package ops

import (
	"context"
	"testing"

	"unigw2api/gui/authstore"
	"unigw2api/gui/config"
)

func TestCredentialMutationsReloadLivePool(t *testing.T) {
	cfg := config.Default()
	cfg.DangerousOps = true
	store, _ := authstore.New(t.TempDir())
	svc := New(cfg, store, nil, nil)
	reloads := 0
	svc.SetReloadAuth(func() error { reloads++; return nil })
	result, err := svc.SaveManualAuth(ManualAuthInput{UID: "test-user", AccessToken: "local-fixture-token"})
	if err != nil || !result.OK || reloads != 1 {
		t.Fatalf("import did not reload: %+v %v %d", result, err, reloads)
	}
	if err := svc.DeleteAccount(context.Background(), "test-user"); err != nil || reloads != 2 {
		t.Fatalf("delete did not reload: %v %d", err, reloads)
	}
}
