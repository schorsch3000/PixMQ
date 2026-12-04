package variable

import "testing"

func TestExtract(t *testing.T) {
	js := `{"temperature": 21.5, "humidity": 40, "on": true, "list": [{"v": "a"}, {"v": "b"}], "key with space": "x", "nested": {"a": 1}}`
	yml := "sensor:\n  temperature: 19.25\n  rooms:\n    - kitchen\n    - bath\nname: Living room\n"
	for _, c := range []struct{ payload, format, query, want string }{
		{js, "", ".temperature", "21.5"},
		{js, "json", "humidity", "40"},
		{js, "", "$.on", "true"},
		{js, "", ".list[1].v", "b"},
		{js, "", ".list.0.v", "a"},
		{js, "", `.["key with space"]`, "x"},
		{js, "", `$['key with space']`, "x"},
		{js, "", ".nested", `{"a":1}`},
		{yml, "", ".sensor.temperature", "19.25"},
		{yml, "yaml", ".sensor.rooms[1]", "bath"},
		{yml, "", "name", "Living room"},
		{"  23.4 \n", "", "", "23.4"},
		{"open", "", "", "open"},
		{"open", "text", "", "open"},
		{`"quoted"`, "", "", "quoted"},
		{js, "", ".", ""}, // replaced below: whole doc
	} {
		if c.query == "." {
			continue
		}
		got, err := Extract([]byte(c.payload), c.format, c.query)
		if err != nil || got != c.want {
			t.Errorf("%q %s %q: got %q, %v; want %q", c.payload, c.format, c.query, got, err, c.want)
		}
	}
	for _, c := range []struct{ payload, format, query string }{
		{js, "", ".nothing"},
		{js, "", ".list[5]"},
		{js, "", ".temperature.x"},
		{js, "", ".list[x]"},
		{"a: [", "yaml", ""},
		{"{", "json", ""},
		{js, "xml", ""},
	} {
		if got, err := Extract([]byte(c.payload), c.format, c.query); err == nil {
			t.Errorf("%q %s %q: got %q, want an error", c.payload, c.format, c.query, got)
		}
	}
	if got, _ := Extract([]byte(`{"a":1}`), "", "."); got != `{"a":1}` {
		t.Errorf("whole document: %q", got)
	}
}
