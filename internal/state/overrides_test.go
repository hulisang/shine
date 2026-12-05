package state

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shine/internal/config"
)

func lastReloadPayload(srv *applyServer) string {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for i := len(srv.requests) - 1; i >= 0; i-- {
		if srv.requests[i].method == http.MethodPut {
			if payload, ok := srv.requests[i].body["payload"].(string); ok {
				return payload
			}
		}
	}
	return ""
}

func TestOverrideMutationsReloadManagedCoreAndUpdatePreview(t *testing.T) {
	s, _, srv := newApplyTest(t)
	startApplyCore(t, s)

	prof, err := s.CreateLocalProfile("Base")
	if err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)

	// 1. Create a global override: managed core reloads with the prepended rule.
	ov, err := s.CreateLocalOverride("RuleAdd", []byte("+rules:\n  - DOMAIN,ov-one.example,DIRECT\n"), true)
	if err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	if !strings.Contains(lastReloadPayload(srv), "ov-one.example") {
		t.Fatalf("managed core did not receive global override: %s", lastReloadPayload(srv))
	}

	// 2. Edit active override YAML: managed core reloads with updated content.
	if err := s.SaveOverrideYAML(ov.ID, "+rules:\n  - DOMAIN,ov-two.example,DIRECT\n"); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	if !strings.Contains(lastReloadPayload(srv), "ov-two.example") {
		t.Fatalf("managed core did not receive edited override: %s", lastReloadPayload(srv))
	}

	// 3. Preview matches what is sent to the core and masks secrets by default.
	if err := s.Store.Update(func(c *config.AppConfig) {
		c.Core.Secret = "preview-secret"
	}); err != nil {
		t.Fatal(err)
	}
	masked, err := s.EffectiveConfigPreview(true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(masked.EffectiveYAML, "ov-two.example") {
		t.Fatalf("effective preview missing override rule: %s", masked.EffectiveYAML)
	}
	if strings.Contains(masked.EffectiveYAML, "preview-secret") {
		t.Fatalf("effective preview leaked secret")
	}

	// 4. Disabling the override reloads core without the override rule.
	if err := s.SetOverrideEnabled(ov.ID, false); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	if strings.Contains(lastReloadPayload(srv), "ov-two.example") {
		t.Fatalf("disabled override still present in core config: %s", lastReloadPayload(srv))
	}

	// 5. Re-enable and bind a second override to active profile; ordering works.
	if err := s.SetOverrideEnabled(ov.ID, true); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	ov2, err := s.CreateLocalOverride("ProfMode", []byte("mode: global\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetProfileOverrides(prof.ID, []string{ov2.ID}); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	if !strings.Contains(lastReloadPayload(srv), "mode: global") {
		t.Fatalf("profile-bound override not applied: %s", lastReloadPayload(srv))
	}

	// 6. Deleting an active override reloads core and removes its effect.
	if err := s.DeleteOverride(ov2.ID); err != nil {
		t.Fatal(err)
	}
	waitApply(t, s)
	if strings.Contains(lastReloadPayload(srv), "mode: global") {
		t.Fatalf("deleted override still present in core config: %s", lastReloadPayload(srv))
	}
}

func TestDownloadOverrideAsyncAppliesWhenGlobal(t *testing.T) {
	s, _, srv := newApplyTest(t)
	startApplyCore(t, s)

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("+rules:\n  - DOMAIN,remote-ov.example,DIRECT\n"))
	}))
	defer remote.Close()

	s.DownloadOverrideAsync(remote.URL+"/ov.yaml", "RemoteOV", "", true)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		s.Drain(nil)
		if len(s.Cfg.Overrides) == 1 && !s.IsOverrideBusy("__import__") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	waitApply(t, s)
	if len(s.Cfg.Overrides) != 1 || s.Cfg.Overrides[0].Name != "RemoteOV" {
		t.Fatalf("remote override not persisted: %+v", s.Cfg.Overrides)
	}
	if !strings.Contains(lastReloadPayload(srv), "remote-ov.example") {
		t.Fatalf("remote global override not applied to core: %s", lastReloadPayload(srv))
	}
}
