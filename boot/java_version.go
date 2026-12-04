package boot

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/paketo-buildpacks/libpak/effect"
	"github.com/paketo-buildpacks/libpak/sherpa"
)

// contributedLayer mirrors the slice of a CNB layer TOML that BellSoft (via libjvm)
// populates: [metadata] carries the resolved dependency version of the runtime that
// was actually contributed into the image.
type contributedLayer struct {
	Metadata struct {
		Version string `toml:"version"`
		// libjvm nests the JRE dependency one level down
		Dependency struct {
			Version string `toml:"version"`
		} `toml:"dependency"`
	} `toml:"metadata"`
}

var javaVersionPattern = regexp.MustCompile(`(?i)\bversion\s+"([^"]+)"`)

// sharedLayersRoot returns the CNB layers root that sibling runtimes publish their layer
// metadata under. The lifecycle always exports CNB_LAYERS_DIR for build steps; an unset value
// is a hard environment error rather than something to guess at.
func sharedLayersRoot(fallback string) (string, error) {
	root := os.Getenv("CNB_LAYERS_DIR")
	if root == "" {
		// not exported for buildpack API 0.7, which this buildpack declares
		root = fallback
	}
	if root == "" {
		return "", errors.New("CNB_LAYERS_DIR is not set")
	}
	return root, nil
}

// JavaMajorVersionFromContribution resolves the major version of the JVM shipped into the
// image from BellSoft's published per-layer TOML metadata (libjvm records the contributed
// runtime's resolved version under [metadata]). Runtime JRE takes precedence over any
// build-time JDK. Missing or unusable metadata yields an error — callers treat that as
// support-unknown and hold their conservative default; a version is never guessed. Layer
// metadata is the most reliable source available during this build phase: the CNB plan
// carries no cross-buildpack entries, and JAVA_HOME may legitimately point at a toolchain
// rather than the launch runtime.
func JavaMajorVersionFromContribution(layersDir string) (int, error) {
	for _, layout := range []string{
		filepath.Join(layersDir, "*", "jre.toml"),
		filepath.Join(layersDir, "*", "jdk.toml"),
	} {
		matches, _ := filepath.Glob(layout)
		for _, match := range matches {
			var layer contributedLayer
			if _, err := toml.DecodeFile(match, &layer); err != nil {
				continue
			}
			version := layer.Metadata.Dependency.Version
			if version == "" {
				version = layer.Metadata.Version
			}
			if version == "" {
				continue
			}
			major, err := javaMajorFromVersion(version)
			if err != nil {
				continue
			}
			return major, nil
		}
	}

	return -1, fmt.Errorf("no parsable contributed JRE/JDK layer metadata found under %s", layersDir)
}

func JavaMajorVersionFromJRE(executor effect.Executor) (int, error) {
	return javaMajorVersionFromCommand(JavaCommand(), executor)
}

func javaMajorVersionFromCommand(javaCommand string, executor effect.Executor) (int, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if err := executor.Execute(effect.Execution{
		Command: javaCommand,
		Args:    []string{"-version"},
		Stdout:  &stdout,
		Stderr:  &stderr,
	}); err != nil {
		return -1, fmt.Errorf("unable to execute %s -version: %w", javaCommand, err)
	}

	outputParts := []string{}
	if s := strings.TrimSpace(stdout.String() + stderr.String()); s != "" {
		outputParts = append(outputParts, s)
	}

	output := strings.TrimSpace(strings.Join(outputParts, "\n"))
	if output == "" {
		return -1, fmt.Errorf("java -version produced no output")
	}

	major, err := JavaMajorVersion(output)
	if err != nil {
		return -1, fmt.Errorf("unable to parse JVM major version: %w", err)
	}

	return major, nil
}

func JavaCommand() string {
	javaCommand := "java"
	if jreHome := sherpa.GetEnvWithDefault("JRE_HOME", sherpa.GetEnvWithDefault("JAVA_HOME", "")); jreHome != "" {
		javaCommand = filepath.Join(jreHome, "bin", "java")
	}
	return javaCommand
}

func JavaMajorVersion(output string) (int, error) {
	matches := javaVersionPattern.FindStringSubmatch(output)
	if len(matches) < 2 {
		return 0, fmt.Errorf("java version string not found in output")
	}

	return javaMajorFromVersion(matches[1])
}

// javaMajorFromVersion reduces a raw JVM version string ("21.0.5", "17", "1.8.0_402-b07",
// "25-ea+37", ...) to its major number, honouring the pre-JEP-223 1.x scheme.
func javaMajorFromVersion(version string) (int, error) {
	version = strings.TrimSpace(version)
	if strings.HasPrefix(version, "1.") && len(version) > 2 {
		version = version[2:]
	}

	segments := strings.FieldsFunc(version, func(r rune) bool {
		return r == '.' || r == '-' || r == '_' || r == '+'
	})
	if len(segments) == 0 {
		return 0, fmt.Errorf("unable to split java version segments from %q", version)
	}

	major, err := strconv.Atoi(segments[0])
	if err != nil {
		return 0, fmt.Errorf("unable to parse java major version from %q: %w", segments[0], err)
	}

	return major, nil
}
