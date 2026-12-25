package taskdef

import "testing"

func TestEmptyTaskFileNamesWhatItLacks(t *testing.T) {
	const path = ".rhizome/tasks/t.yml"
	for _, data := range []string{"", "# later\n"} {
		_, problems := Load([]string{path}, func(string) ([]byte, error) { return []byte(data), nil })
		if len(problems) != 1 || problems[0] != (Problem{Path: path, Message: "name is required"}) {
			t.Fatalf("%q: %+v", data, problems)
		}
	}
}
