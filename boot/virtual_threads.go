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
// See https://github.com/paketo-buildpacks/spring-boot/issues/419
// Spring Boot only honours the property on Java 21 or newer (see MinJavaMajorForVirtualThreads).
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

// detectVirtualThreadsRequested implements constrained static analysis of the application
// configuration as discussed in https://github.com/paketo-buildpacks/spring-boot/issues/419. Fully
// resolving Spring Boot's configuration model (config locations, imports, environment contributions
// and which profiles will be active) is not feasible at build time, so the analysis is limited to
// the literal application.properties, application.yml and application.yaml files packaged into the
// application, consulted in Spring Boot's own precedence order. The first file declaring
// VirtualThreadsProperty owns the outcome, even when the declared value cannot be interpreted as a
// boolean (such an application would fail to bind it at startup anyway). Profile-conditional YAML
// documents are ignored. Anything unparseable or not
// clearly recognized likewise resolves to not enabled, so every gap in this analysis keeps today's
// conservative thread count. Whether the selected JVM can honour the property at all is enforced
// separately by NewWebApplicationResolver while deciding support.
func detectVirtualThreadsRequested(classesDir string) bool {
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

	p, err := properties.Load(b, properties.UTF8)
	if err != nil {
		return false, false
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
