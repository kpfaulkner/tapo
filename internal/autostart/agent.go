package autostart

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// agent is a macOS LaunchAgent: a file that names a program to run at login. The
// code works on every system, so that it can be tested there.
type agent struct {
	dir, label string
}

func (a agent) path() string { return filepath.Join(a.dir, a.label+".plist") }

func (a agent) get() ([]string, error) {
	b, err := os.ReadFile(a.path())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	command, err := agentCommand(b)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", a.path(), err)
	}
	return command, nil
}

func (a agent) set(command []string) error {
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		return err
	}
	// macOS ignores the file if others can write to it.
	return os.WriteFile(a.path(), agentText(a.label, command), 0o644)
}

func (a agent) remove() error {
	if err := os.Remove(a.path()); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// agentText returns the contents of the file. AssociatedBundleIdentifiers makes
// macOS use the app's permissions and show the app's name in Login Items.
func agentText(label string, command []string) []byte {
	var b bytes.Buffer
	text := func(s string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(s)) // a buffer never fails
		return e.String()
	}
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	fmt.Fprintf(&b, "\t<key>Label</key>\n\t<string>%s</string>\n", text(label))
	fmt.Fprintf(&b, "\t<key>AssociatedBundleIdentifiers</key>\n\t<string>%s</string>\n", text(BundleID))
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, c := range command {
		fmt.Fprintf(&b, "\t\t<string>%s</string>\n", text(c))
	}
	b.WriteString("\t</array>\n\t<key>RunAtLoad</key>\n\t<true/>\n</dict>\n</plist>\n")
	return b.Bytes()
}

// agentCommand returns the command in the contents of a file.
func agentCommand(contents []byte) ([]string, error) {
	d := xml.NewDecoder(bytes.NewReader(contents))
	key := ""
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("it has no command")
		}
		if err != nil {
			return nil, err
		}
		start, ok := t.(xml.StartElement)
		if !ok {
			continue
		}
		switch {
		case start.Name.Local == "key":
			if err := d.DecodeElement(&key, &start); err != nil {
				return nil, err
			}
		case start.Name.Local == "array" && key == "ProgramArguments":
			var array struct {
				Strings []string `xml:"string"`
			}
			if err := d.DecodeElement(&array, &start); err != nil {
				return nil, err
			}
			return array.Strings, nil
		}
	}
}
