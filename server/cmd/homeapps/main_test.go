package main

import "testing"

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestFlagsOverrideEnvOverrideDefaults(t *testing.T) {
	c, err := parseFlags(nil, env(nil))
	if err != nil || c.port != 8686 || c.host != "0.0.0.0" {
		t.Errorf("defaults = %+v, %v", c, err)
	}
	// HOMEAPPS_HOSTMAN is what an install from before discovery left in its
	// settings file: it is ignored, not an error.
	e := env(map[string]string{"PORT": "9000", "HOST": "127.0.0.1", "HOMEAPPS_HOSTMAN": "http://pi5:8899"})
	if c, err = parseFlags(nil, e); err != nil || c.port != 9000 || c.host != "127.0.0.1" {
		t.Errorf("env not used: %+v, %v", c, err)
	}
	if c, _ = parseFlags([]string{"--port", "9100", "--host", "::"}, e); c.port != 9100 || c.host != "::" {
		t.Errorf("flags should win over env: %+v", c)
	}
}

func TestFlagErrors(t *testing.T) {
	if _, err := parseFlags(nil, env(map[string]string{"PORT": "abc"})); err == nil {
		t.Error("bad PORT accepted")
	}
	if _, err := parseFlags([]string{"--port", "70000"}, env(nil)); err == nil {
		t.Error("out-of-range port accepted")
	}
}

func TestDataDir(t *testing.T) {
	cases := []struct {
		env  map[string]string
		args []string
		want string
	}{
		{map[string]string{"HOME": "/home/me"}, nil, "/home/me/.config/homeapps"},
		{map[string]string{"HOME": "/home/me", "STATE_DIRECTORY": "/var/lib/homeapps:/var/lib/other"}, nil, "/var/lib/homeapps"},
		{map[string]string{"STATE_DIRECTORY": "/var/lib/homeapps", "HOMEAPPS_DATA": "/srv/ha"}, nil, "/srv/ha"},
		{map[string]string{"HOMEAPPS_DATA": "/srv/ha"}, []string{"--data", "/tmp/x"}, "/tmp/x"},
	}
	for _, c := range cases {
		got, err := parseFlags(c.args, env(c.env))
		if err != nil || got.dataDir != c.want {
			t.Errorf("env %v args %v: data %q, %v; want %q", c.env, c.args, got.dataDir, err, c.want)
		}
	}
}
