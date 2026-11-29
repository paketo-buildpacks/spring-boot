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
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// VirtualThreadsProperty is the Spring Boot property that switches the embedded web servers to
// serving requests on JDK virtual threads. Applications using virtual threads have significantly
// fewer live platform threads at runtime, so far less stack memory needs to be reserved for them.
// See https://github.com/paketo-buildpacks/spring-boot/issues/419
const VirtualThreadsProperty = "spring.threads.virtual.enabled"

const (
	applicationPropertiesFile = "application.properties"
	applicationYMLFile        = "application.yml"
	applicationYAMLFile       = "application.yaml"
)

// yamlProfileActivationKeys are the configuration keys that mark a YAML document as applying only
// under a profile (or other conditions). Which profiles are active is a runtime decision that the
// buildpack cannot know, so such documents are ignored.
var yamlProfileActivationKeys = []string{
	"spring.config.activate.on-profile",
	"spring.profiles",
}

// detectVirtualThreads implements constrained static analysis of the application configuration as
// discussed in https://github.com/paketo-buildpacks/spring-boot/issues/419. Fully resolving Spring
// Boot's configuration model (config locations, imports, environment contributions, and which
// profiles will be active) is not feasible at build time, so only the literal application.properties,
// application.yml, and application.yaml files packaged into the application are inspected, in that
// order. The first file that explicitly sets VirtualThreadsProperty decides the outcome, mirroring
// Spring Boot's own precedence between those files. YAML documents gated behind a profile are
// ignored, and anything unparseable or not clearly recognized resolves to false so that the
// conservative default thread count is preserved.
func detectVirtualThreads(classesDir string) bool {
	if enabled, ok := propertiesFileVirtualThreadsSetting(filepath.Join(classesDir, applicationPropertiesFile)); ok {
		return enabled
	}

	for _, file := range []string{applicationYMLFile, applicationYAMLFile} {
		if enabled, ok := yamlFileVirtualThreadsSetting(filepath.Join(classesDir, file)); ok {
			return enabled
		}
	}

	return false
}

// propertiesFileVirtualThreadsSetting looks for VirtualThreadsProperty in a .properties formatted
// file, returning the resulting setting and whether the property is declared at all. Once a file
// declares the property, it owns the outcome even when the declared value cannot be interpreted
// (Spring would fail to bind such a value anyway, so settling on disabled never falls through to a
// lower-precedence file). Multiple declarations follow java.util.Properties semantics: the last one
// wins. Malformed or unreadable input yields not-declared so detection keeps today's default.
func propertiesFileVirtualThreadsSetting(path string) (bool, bool) {
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	defer func() { _ = f.Close() }()

	enabled := false
	declared := false

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		key, value, ok := parsePropertiesLine(scanner.Text())
		if !ok || key != VirtualThreadsProperty {
			continue
		}

		v, ok := booleanValue(value)
		enabled = ok && v
		declared = true
	}
	if err := scanner.Err(); err != nil {
		return false, false
	}

	return enabled, declared
}

// parsePropertiesLine splits a single java.util.Properties style line into its key and value.
// Blank lines and '#' or '!' comment lines are rejected. The key ends at the first unescaped '=' ,
// ':' or whitespace: a following '=' or ':' (or just whitespace, which is also a valid separator)
// introduces the value; a key ending the line without either has no value and is rejected.
// Backslash escapes neutralize the character that follows them while searching for the key
// terminator, so escaped separators cannot cause a spurious key match. Following
// java.util.Properties.load semantics, a '#' inside the value is part of the value, so unusual
// spellings simply resolve to an unrecognized boolean and leave detection untouched. Line
// continuations and unicode escapes are not supported.
func parsePropertiesLine(line string) (string, string, bool) {
	trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
		return "", "", false
	}

	runes := []rune(trimmed)

	end := 0
	for end < len(runes) {
		r := runes[end]
		if r == '\\' {
			end += 2
			continue
		}
		if r == '=' || r == ':' || unicode.IsSpace(r) {
			break
		}
		end++
	}
	if end > len(runes) {
		end = len(runes)
	}

	var key strings.Builder
	for j := 0; j < end; j++ {
		if runes[j] == '\\' && j+1 < end {
			j++
		}
		key.WriteRune(runes[j])
	}

	i := end
	for i < len(runes) && unicode.IsSpace(runes[i]) {
		i++
	}

	separator := false
	if i < len(runes) && (runes[i] == '=' || runes[i] == ':') {
		separator = true
		i++
		for i < len(runes) && unicode.IsSpace(runes[i]) {
			i++
		}
	}

	if !separator && i >= len(runes) {
		return "", "", false
	}

	return key.String(), string(runes[i:]), true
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
			return false, false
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

// booleanValue accepts the textual boolean spellings that Spring Boot converts to true and false,
// reporting unrecognized text so that callers treat it as an unset value.
func booleanValue(text string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "true", "on", "yes", "1":
		return true, true
	case "false", "off", "no", "0":
		return false, true
	}

	return false, false
}
