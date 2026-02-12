package cor

import (
	"cnl/cfg"
	"os"
	"path/filepath"
	"testing"
)

func TestCoreFacade(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "cor_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	confFile := filepath.Join(tmpDir, "test.cfg")
	confContent := `
app.name = TestApp
[log]
    level = debug
    console = true
[server]
    port = 9000
`
	if err := os.WriteFile(confFile, []byte(confContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Test Init
	if err := Init(confFile); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer Close()

	// Test Config Accessors
	if GetString("app.name") != "TestApp" {
		t.Errorf("Expected TestApp, got %s", GetString("app.name"))
	}
	if GetInt("server.port") != 9000 {
		t.Errorf("Expected 9000, got %d", GetInt("server.port"))
	}

	// Test ConfigInstance
	conf := ConfigInstance()
	if conf == nil {
		t.Fatal("ConfigInstance returned nil")
	}

	// Test Schema Validation via Facade
	schema := cfg.Schema{
		"app.name": {Type: "string", Required: true},
		"server.port": {Type: "int", Required: true},
	}
	if err := conf.Validate(schema); err != nil {
		t.Errorf("Validation failed: %v", err)
	}

	// Test Logging via Facade (just ensure no panic)
	Debug("test debug")
	Infof("test info %s", "formatted")
	Warn("test warn")
	Errorf("test error %d", 500)
}

func TestUninitializedCore(t *testing.T) {
	// Reset globalConfig for this test
	mu.Lock()
	globalConfig = nil
	mu.Unlock()

	// Should not panic and return defaults
	if GetString("any.key") != "" {
		t.Errorf("Expected empty string for uninitialized core")
	}
	if GetInt("any.port") != 0 {
		t.Errorf("Expected 0 for uninitialized core")
	}
	
	// ConfigInstance should return a valid empty config
	if ConfigInstance() == nil {
		t.Error("ConfigInstance should not return nil even if uninitialized")
	}
}
