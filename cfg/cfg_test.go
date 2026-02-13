package cfg

import (
	"os"
	"strconv"
	"testing"
	"time"
)

func TestConfig_Basic(t *testing.T) {
	conf := `
app.name = TestApp
app.version = 1.0.0
[server]
    host = localhost
    port = 8080
`
	c := NewConfig()
	err := c.ParseBytes([]byte(conf))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	if c.GetString("app.name") != "TestApp" {
		t.Errorf("Expected TestApp, got %s", c.GetString("app.name"))
	}
	if c.GetInt("server.port") != 8080 {
		t.Errorf("Expected 8080, got %d", c.GetInt("server.port"))
	}
}

func TestConfig_Indentation(t *testing.T) {
	conf := `
[database]
    driver = postgres
    [database.pool]
        max_open = 50
    [database.slave]
        host = slave-db
`
	c := NewConfig()
	err := c.ParseBytes([]byte(conf))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	if c.GetString("database.driver") != "postgres" {
		t.Errorf("Expected postgres, got %s", c.GetString("database.driver"))
	}
	if c.GetInt("database.pool.max_open") != 50 {
		t.Errorf("Expected 50, got %d", c.GetInt("database.pool.max_open"))
	}
	if c.GetString("database.slave.host") != "slave-db" {
		t.Errorf("Expected slave-db, got %s", c.GetString("database.slave.host"))
	}
}

func TestConfig_Multiline(t *testing.T) {
	conf := `
app.motd = """
Line 1
Line 2
"""
[next]
    key = value
`
	c := NewConfig()
	err := c.ParseBytes([]byte(conf))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	expected := "Line 1\nLine 2"
	if c.GetString("app.motd") != expected {
		t.Errorf("Expected %q, got %q", expected, c.GetString("app.motd"))
	}
	if c.GetString("next.key") != "value" {
		t.Errorf("Expected value, got %s", c.GetString("next.key"))
	}
}

func TestConfig_Slice(t *testing.T) {
	conf := `
[[users]]
    name = alice
[[users]]
    name = bob
`
	c := NewConfig()
	err := c.ParseBytes([]byte(conf))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	users, ok := c.GetSlice("users")
	if !ok {
		t.Fatal("Expected users slice")
	}
	if len(users) != 2 {
		t.Fatalf("Expected 2 users, got %d", len(users))
	}
	if users[0].GetString("name") != "alice" {
		t.Errorf("Expected alice, got %s", users[0].GetString("name"))
	}
	if users[1].GetString("name") != "bob" {
		t.Errorf("Expected bob, got %s", users[1].GetString("name"))
	}
}

func TestConfig_HotReload(t *testing.T) {
	f, _ := os.CreateTemp("", "config_reload_*.cfg")
	defer os.Remove(f.Name())
	f.WriteString("key = val1\n")
	f.Close()

	c, _ := Load(f.Name())
	if c.GetString("key") != "val1" {
		t.Fatal("Initial load failed")
	}

	c.Watch()
	defer c.StopWatch()

	// Wait a bit to ensure mod time changes
	time.Sleep(1 * time.Second)

	// Update file
	os.WriteFile(f.Name(), []byte("key = val2\n"), 0644)

	// Wait for reload (ticker is 2s)
	time.Sleep(5 * time.Second)

	if c.GetString("key") != "val2" {
		t.Errorf("Hot reload failed, got %s", c.GetString("key"))
	}
}

func TestConfig_Env(t *testing.T) {
	os.Setenv("TEST_VAR", "env_value")
	defer os.Unsetenv("TEST_VAR")

	conf := `
key1 = ${TEST_VAR}
key2 = ${NON_EXISTENT:default_value}
`
	c := NewConfig()
	err := c.ParseBytes([]byte(conf))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	if c.GetString("key1") != "env_value" {
		t.Errorf("Expected env_value, got %s", c.GetString("key1"))
	}
	if c.GetString("key2") != "default_value" {
		t.Errorf("Expected default_value, got %s", c.GetString("key2"))
	}
}

func TestConfig_Braces(t *testing.T) {
	conf := `
server {
    port = 8080
    ssl {
        enabled = true
    }
}
`
	c := NewConfig()
	err := c.ParseBytes([]byte(conf))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	if c.GetInt("server.port") != 8080 {
		t.Errorf("Expected 8080, got %d", c.GetInt("server.port"))
	}
	if !c.GetBool("server.ssl.enabled") {
		t.Error("Expected server.ssl.enabled to be true")
	}
}

func TestConfig_Concurrency(t *testing.T) {
	c := NewConfig()
	c.Set("key", "initial")

	done := make(chan bool)
	// Multiple readers
	for i := 0; i < 10; i++ {
		go func(id int) {
			for j := 0; j < 1000; j++ {
				_ = c.GetString("key")
			}
			done <- true
		}(i)
	}

	// One writer
	go func() {
		for i := 0; i < 100; i++ {
			c.Set("key", "val"+strconv.Itoa(i))
			time.Sleep(1 * time.Millisecond)
		}
		done <- true
	}()

	for i := 0; i < 11; i++ {
		<-done
	}
}

func TestConfig_DataTypes(t *testing.T) {
	conf := `
float = 3.14
duration = 5s
list = a, b, c
bool_true = true
bool_false = false
`
	c := NewConfig()
	c.ParseBytes([]byte(conf))

	if c.GetFloat64("float") != 3.14 {
		t.Errorf("Expected 3.14, got %f", c.GetFloat64("float"))
	}
	if c.GetDuration("duration") != 5*time.Second {
		t.Errorf("Expected 5s, got %v", c.GetDuration("duration"))
	}
	list := c.GetStrings("list")
	if len(list) != 3 || list[0] != "a" || list[1] != "b" || list[2] != "c" {
		t.Errorf("Expected [a b c], got %v", list)
	}
	if !c.GetBool("bool_true") || c.GetBool("bool_false") {
		t.Error("Bool parsing failed")
	}
}

func TestConfig_Defaults(t *testing.T) {
	c := NewConfig()
	if c.GetStringDefault("missing", "def") != "def" {
		t.Error("GetStringDefault failed")
	}
	if c.GetIntDefault("missing", 123) != 123 {
		t.Error("GetIntDefault failed")
	}
	if c.GetBoolDefault("missing", true) != true {
		t.Error("GetBoolDefault failed")
	}
	if c.GetDurationDefault("missing", time.Hour) != time.Hour {
		t.Error("GetDurationDefault failed")
	}
}

func TestConfig_Validation(t *testing.T) {
	conf := `
port = 8080
name = app
`
	c := NewConfig()
	c.ParseBytes([]byte(conf))

	schema := Schema{
		"port": {Type: "int", Required: true},
		"name": {Type: "string", Required: true},
		"missing": {Type: "string", Required: false},
	}

	if err := c.Validate(schema); err != nil {
		t.Errorf("Validation failed: %v", err)
	}

	schema["required_missing"] = SchemaRule{Type: "string", Required: true}
	if err := c.Validate(schema); err == nil {
		t.Error("Expected validation error for missing required key")
	}
}

func TestConfig_CaseSensitivity(t *testing.T) {
	conf := `Key = Value`
	
	// Case sensitive (default)
	c1 := NewConfig()
	c1.ParseBytes([]byte(conf))
	if c1.GetString("key") != "" {
		t.Error("Expected empty for wrong case when sensitive")
	}
	if c1.GetString("Key") != "Value" {
		t.Error("Expected Value for correct case")
	}

	// Case insensitive
	c2 := NewConfig()
	c2.CaseSensitive = false
	c2.ParseBytes([]byte(conf))
	if c2.GetString("key") != "Value" {
		t.Error("Expected Value for any case when insensitive")
	}
}

func TestConfig_SaveLoad(t *testing.T) {
	c := NewConfig()
	c.Set("app.name", "test")
	c.Set("server.port", 80)

	str, err := c.SaveToString()
	if err != nil {
		t.Fatal(err)
	}

	c2 := NewConfig()
	if err := c2.ParseBytes([]byte(str)); err != nil {
		t.Fatal(err)
	}

	if c2.GetString("app.name") != "test" || c2.GetInt("server.port") != 80 {
		t.Error("Save/Load cycle failed")
	}
}

func TestConfig_NestedBind(t *testing.T) {
	type ServerConfig struct {
		Host string `cfg:"host"`
		Port int    `cfg:"port"`
	}
	type AppConfig struct {
		Name   string       `cfg:"name"`
		Server ServerConfig `cfg:"server"`
	}

	conf := `
name = MyApp
[server]
    host = 127.0.0.1
    port = 8080
`
	c := NewConfig()
	c.ParseBytes([]byte(conf))

	var app AppConfig
	if !c.Bind("", &app) {
		t.Fatal("Failed to bind nested struct")
	}

	if app.Name != "MyApp" || app.Server.Host != "127.0.0.1" || app.Server.Port != 8080 {
		t.Errorf("Nested bind results incorrect: %+v", app)
	}
}

func TestConfig_AdaptiveIndentation(t *testing.T) {
	tests := []struct {
		name    string
		conf    string
		key     string
		wantVal int
	}{
		{"2 spaces", "[sec]\n  key = 1", "sec.key", 1},
		{"4 spaces", "[sec]\n    key = 2", "sec.key", 2},
		{"Tabs", "[sec]\n\tkey = 3", "sec.key", 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewConfig()
			if err := c.ParseBytes([]byte(tt.conf)); err != nil {
				t.Fatal(err)
			}
			if c.GetInt(tt.key) != tt.wantVal {
				t.Errorf("Expected %d, got %d", tt.wantVal, c.GetInt(tt.key))
			}
		})
	}
}

func BenchmarkConfig_GetDotted(b *testing.B) {
	c := NewConfig()
	c.Set("server.pool.max_open", 100)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = c.GetInt("server.pool.max_open")
		}
	})
}

func BenchmarkConfig_ExpandEnv(b *testing.B) {
	os.Setenv("BENCH_VAR", "some_value")
	c := NewConfig()
	c.Set("key_no_env", "just_a_string")
	c.Set("key_with_env", "prefix_${BENCH_VAR}_suffix")

	b.Run("NoEnv", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = c.GetString("key_no_env")
		}
	})

	b.Run("WithEnv", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = c.GetString("key_with_env")
		}
	})
}

func BenchmarkConfig_Bind(b *testing.B) {
	type Config struct {
		Name string `cfg:"name"`
		Port int    `cfg:"port"`
	}
	c := NewConfig()
	c.Set("name", "bench")
	c.Set("port", 80)
	var cfg Config

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Bind("", &cfg)
	}
}

func BenchmarkConfig_Get(b *testing.B) {
	c := NewConfig()
	c.Set("key", "value")
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = c.GetString("key")
		}
	})
}

func BenchmarkConfig_Set(b *testing.B) {
	c := NewConfig()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Set("key", "value")
	}
}
