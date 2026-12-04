/*
 * Copyright 2018-2020 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package boot

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/magiconair/properties"
	"gopkg.in/yaml.v3"
)

// VirtualThreadsProperty is the Spring Boot property that switches the embedded web servers to
// serving requests on JDK virtual threads. Applications using virtual threads have significantly
// fewer live platform threads at runtime, so far less stack memory needs to be reserved for them.
// Spring Boot only honours the property on Java 21 or newer (see MinJavaMajorForVirtualThreads).
// See https://github.com/paketo-buildpacks/spring-boot/issues/419
const VirtualThreadsProperty = "spring.threads.virtual.enabled"

const (
	applicationPropertiesFile = "application.properties"
	applicationYMLFile        = "application.yml"
	applicationYAMLFile       = "application.yaml"
)

// profileSpecificConfigGlobs match the profile-specific Spring Boot configuration files. Their
// activation depends on which profiles are active at runtime, something the buildpack cannot know,
// so a mention of the property in any of them makes the whole decision unknown.
var profileSpecificConfigGlobs = []string{
	"application-*.properties",
	"application-*.yml",
	"application-*.yaml",
}

// yamlProfileActivationKeys are the configuration keys that mark a YAML document as applying only
// under a profile (or other conditions). Which profiles are active is a runtime decision that the
// buildpack cannot know, so such documents are ignored.
var yamlProfileActivationKeys = []string{
	"spring.config.activate.on-profile",
	"spring.profiles",
}

// detectVirtualThreadsRequested implements constrained static analysis of the application
// configuration as discussed in https://github.com/paketo-buildpacks/spring-boot/issues/419. Fully
// resolving Spring Boot's configuration model (config locations, imports, environment contributions
// and which profiles will be active) is not feasible at build time, so the analysis is limited to
// the literal application.properties, application.yml and application.yaml files packaged into the
// application, consulted in Spring Boot's own precedence order. The first file declaring
// VirtualThreadsProperty owns the outcome, even when the declared value cannot be interpreted as a
// boolean (such an application would fail to bind it at startup anyway). Profile-conditional YAML
// documents are ignored, and a mention of the property in any profile-specific configuration file
// makes the outcome unknown because activation is a runtime decision. Anything unparseable or not
// clearly recognized likewise resolves to not enabled, so every gap in this analysis keeps today's
// conservative thread count. Whether the selected JVM can honour the property at all is enforced
// separately by NewWebApplicationResolver while deciding support.
//
// Known limitation inherited by any static snapshot: OS environment variables (relaxed binding —
// SPRING_THREADS_VIRTUAL_ENABLED overrides spring.threads.virtual.enabled), -D system properties
// such as those arriving via JAVA_TOOL_OPTIONS, and runtime-reachable config (GitVault etc.) all
// outrank packaged files in Spring Boot's property order yet are invisible during the build phase.
// A deployment that flips the value dynamically must pin BPL_JVM_THREAD_COUNT itself — the same
// contract used for any hand-tuned sizing. Notably this cuts both ways: an env-driven flip from a
// packaged true back to false is the one scenario with downside risk (fewer platform threads are
// accounted than may run).
func detectVirtualThreadsRequested(classesDir string) bool {
	if mentioned, err := profileSpecificFilesMentionProperty(classesDir); err != nil || mentioned {
		return false
	}

	if enabled, declared := propertiesFileVirtualThreadsSetting(filepath.Join(classesDir, applicationPropertiesFile)); declared {
		return enabled
	}

	for _, file := range []string{applicationYMLFile, applicationYAMLFile} {
		if enabled, declared := yamlFileVirtualThreadsSetting(filepath.Join(classesDir, file)); declared {
			return enabled
		}
	}

	return false
}

// profileSpecificFilesMentionProperty reports whether any application-*.{properties,yml,yaml} file
// mentions VirtualThreadsProperty anywhere, including inside profile-gated documents: with more than
// one potentially active configuration source the effective value is unknowable at build time. Any
// file that cannot be parsed is treated conservatively and surfaced as an error, which callers must
// also read as "unknown".
func profileSpecificFilesMentionProperty(classesDir string) (bool, error) {
	for _, pattern := range profileSpecificConfigGlobs {
		matches, err := filepath.Glob(filepath.Join(classesDir, pattern))
		if err != nil {
			return false, fmt.Errorf("unable to look for %s in %s\n%w", pattern, classesDir, err)
		}

		for _, match := range matches {
			info, err := os.Stat(match)
			if err != nil {
				return false, fmt.Errorf("unable to stat %s\n%w", match, err)
			}
			if info.IsDir() {
				continue
			}

			switch strings.ToLower(filepath.Ext(match)) {
			case ".properties":
				b, err := os.ReadFile(match)
				if err != nil {
					return false, fmt.Errorf("unable to read %s\n%w", match, err)
				}
				p, err := loadProperties(b)
				if err != nil {
					return false, fmt.Errorf("unable to parse %s\n%w", match, err)
				}
				if _, found := p.Get(VirtualThreadsProperty); found {
					return true, nil
				}
			case ".yml", ".yaml":
				f, err := os.Open(match)
				if err != nil {
					return false, fmt.Errorf("unable to open %s\n%w", match, err)
				}
				decoder := yaml.NewDecoder(f)
				for {
					var document interface{}
					err := decoder.Decode(&document)
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						_ = f.Close()
						return false, fmt.Errorf("unable to parse %s\n%w", match, err)
					}
					if yamlNodeMentionsProperty(document, "") {
						_ = f.Close()
						return true, nil
					}
				}
				_ = f.Close()
			}
		}
	}

	return false, nil
}

// yamlNodeMentionsProperty recursively searches a decoded YAML tree for VirtualThreadsProperty,
// matching both nested mappings (spring -> threads -> virtual -> enabled) and keys that are already
// dotted in the source. Unlike the decision logic for the base configuration files, gated documents
// are scanned here as well: the question is whether anything might change the answer, not what it
// says.
func yamlNodeMentionsProperty(node interface{}, prefix string) bool {
	path := func(key string) string {
		if prefix == "" {
			return key
		}
		return prefix + "." + key
	}

	switch typed := node.(type) {
	case map[string]interface{}:
		for key, child := range typed {
			candidate := path(key)
			if candidate == VirtualThreadsProperty || yamlNodeMentionsProperty(child, candidate) {
				return true
			}
		}
	case map[interface{}]interface{}:
		for key, child := range typed {
			candidate := path(fmt.Sprint(key))
			if candidate == VirtualThreadsProperty || yamlNodeMentionsProperty(child, candidate) {
				return true
			}
		}
	case []interface{}:
		for _, child := range typed {
			if yamlNodeMentionsProperty(child, prefix) {
				return true
			}
		}
	}

	return false
}

// propertiesFileVirtualThreadsSetting looks for VirtualThreadsProperty in a .properties formatted
// file, returning the resulting setting and whether the property is declared at all. Parsing is
// delegated to magiconair/properties, the same library the rest of this buildpack uses for
// manifest handling, so escapes, continuations, separators and last-declaration-wins behave exactly
// like java.util.Properties. Once a file declares the property, it owns the outcome even when the
// declared value cannot be interpreted (Spring would fail to bind such a value anyway), so the
// result never silently defers to a lower-precedence file. A malformed or unreadable file yields
// not-declared so detection keeps today's default.
func propertiesFileVirtualThreadsSetting(path string) (bool, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}

	p, err := loadProperties(b)
	if err != nil {
		// the file exists but cannot be parsed: settle on disabled instead of deferring to YAML
		return false, true
	}

	value, found := p.Get(VirtualThreadsProperty)
	if !found {
		return false, false
	}

	enabled, ok := booleanValue(fmt.Sprint(value))
	return ok && enabled, true
}

// yamlFileVirtualThreadsSetting looks for VirtualThreadsProperty in a YAML formatted Spring Boot
// configuration file, returning the resulting setting and whether the property is declared at all.
// Like the properties variant above, an unconditional document that mentions the property settles
// the outcome for this file even when its value cannot be interpreted; among unconditional
// documents the last mention wins, mirroring Spring Boot's multi-document semantics. Documents
// carrying profile activation keys are ignored entirely. A syntax error abandons the file rather
// than risk a wrong decision, leaving it not-declared.
func yamlFileVirtualThreadsSetting(path string) (bool, bool) {
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	defer func() { _ = f.Close() }()

	enabled := false
	declared := false

	decoder := yaml.NewDecoder(f)
	for {
		var document map[string]interface{}
		if err := decoder.Decode(&document); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return false, true
		}
		if document == nil {
			continue
		}

		flat := make(map[string]interface{})
		flattenYAML("", document, flat)

		if profileConditionalDocument(flat) {
			continue
		}

		value, ok := flat[VirtualThreadsProperty]
		if !ok {
			continue
		}

		v, ok := booleanValue(fmt.Sprint(value))
		enabled = ok && v
		declared = true
	}

	return enabled, declared
}

// flattenYAML reduces nested YAML mappings to dotted-path leaf values, e.g. the combination of
// spring: { threads: { virtual: { enabled: true } } } produces the key spring.threads.virtual.enabled.
// Keys that are already dotted in the source ("spring.threads.virtual.enabled: true") land on the
// same path, so both Spring Boot supported styles are recognized. Non-scalar values are stored as
// they are; they fail boolean conversion instead of being mistaken for a setting.
func flattenYAML(prefix string, value interface{}, flat map[string]interface{}) {
	switch typed := value.(type) {
	case map[string]interface{}:
		for key, child := range typed {
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			flattenYAML(path, child, flat)
		}
	case map[interface{}]interface{}:
		for key, child := range typed {
			path := fmt.Sprintf("%v", key)
			if prefix != "" {
				path = prefix + "." + path
			}
			flattenYAML(path, child, flat)
		}
	default:
		if prefix != "" {
			flat[prefix] = value
		}
	}
}

func profileConditionalDocument(flat map[string]interface{}) bool {
	for _, key := range yamlProfileActivationKeys {
		if _, ok := flat[key]; ok {
			return true
		}
	}
	return false
}

// loadProperties parses without expanding ${...} references: Spring resolves those against sources
// the buildpack cannot see, and expansion makes the library reject files that Spring accepts.
func loadProperties(b []byte) (*properties.Properties, error) {
	l := properties.Loader{Encoding: properties.UTF8, DisableExpansion: true}
	return l.LoadBytes(b)
}

// booleanValue accepts the textual boolean spellings that Spring Boot converts to true and false,
// reporting unrecognized text so callers can distinguish an enabled declaration from a broken one.
func booleanValue(text string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "true", "on", "yes", "1":
		return true, true
	case "false", "off", "no", "0":
		return false, true
	}

	return false, false
}
