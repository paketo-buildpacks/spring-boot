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

package boot_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	"github.com/sclevine/spec"

	"github.com/paketo-buildpacks/spring-boot/v5/boot"
)

func testWebApplicationTypeResolver(t *testing.T, context spec.G, it spec.S) {
	var (
		Expect = NewWithT(t).Expect

		path string
	)

	it.Before(func() {
		var err error

		path, err = os.MkdirTemp("", "native-image-application")
		Expect(err).NotTo(HaveOccurred())
	})

	it.After(func() {
		Expect(os.RemoveAll(path)).To(Succeed())
	})

	context("classes", func() {

		var Touch = func(name string) {
			file := filepath.Join(path, fmt.Sprintf("%s.class", strings.ReplaceAll(name, ".", "/")))
			Expect(os.MkdirAll(filepath.Dir(file), 0755)).To(Succeed())
			Expect(os.WriteFile(file, []byte{}, 0644)).To(Succeed())
		}

		it("no indicators", func() {
			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.None))
		})

		it("WebFluxIndicator", func() {
			Touch(boot.WebFluxIndicatorClass)

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.Reactive))
		})

		it("WebFluxIndicator, WebMVCIndicator", func() {
			Touch(boot.WebFluxIndicatorClass)
			Touch(boot.WebMVCIndicatorClass)

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.None))
		})

		it("WebFluxIndicator, JerseyIndicator", func() {
			Touch(boot.WebFluxIndicatorClass)
			Touch(boot.JerseyIndicatorClass)

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.None))
		})

		it("ServletIndicatorClasses Javax", func() {
			Touch(boot.JavaxServlet)
			Touch(boot.ConfigurableWebApplicationContextIndicatorClass)

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.Servlet))
		})

		it("ServletIndicatorClasses Jakarta", func() {
			Touch(boot.JakartaServlet)
			Touch(boot.ConfigurableWebApplicationContextIndicatorClass)

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.Servlet))
		})

		it("Servlets only", func() {
			Touch(boot.JakartaServlet)
			Touch(boot.JavaxServlet)

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.None))
		})
	})

	context("lib", func() {

		var Copy = func(name string) {
			in, err := os.Open(filepath.Join("testdata", "web-application-type", name))
			Expect(err).NotTo(HaveOccurred())
			defer func() { _ = in.Close() }()

			out, err := os.OpenFile(filepath.Join(path, name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
			Expect(err).NotTo(HaveOccurred())
			defer func() { _ = out.Close() }()

			_, err = io.Copy(out, in)
			Expect(err).NotTo(HaveOccurred())
		}

		it("no indicators", func() {
			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.None))
		})

		it("WebFluxIndicator", func() {
			Copy("webfluxindicator.jar")

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.Reactive))
		})

		it("WebFluxIndicator, WebMVCIndicator", func() {
			Copy("webfluxindicatorwebmvcindicator.jar")

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.None))
		})

		it("WebFluxIndicator, JerseyIndicator", func() {
			Copy("webfluxindicatorjerseyindicator.jar")

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.None))
		})

		it("ServletIndicatorClasses", func() {
			Copy("servletindicators.jar")

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.Servlet))
		})

		it("ServletIndicatorClasses Jakarta", func() {
			Copy("servletindicators-jakarta.jar")

			w, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).NotTo(HaveOccurred())

			Expect(w.Resolve()).To(Equal(boot.Servlet))
		})

		it("did not go well", func() {
			Copy("not-a-jar.jar")

			_, err := boot.NewWebApplicationResolver(path, path, "")
			Expect(err).To(HaveOccurred())
		})
	})

	context("virtual threads", func() {

		jvmLayers := func(version string) {
			root, err := os.MkdirTemp(path, "cnb-layers")
			Expect(err).NotTo(HaveOccurred())
			bp := filepath.Join(root, "bellsoft-liberica")
			Expect(os.MkdirAll(bp, 0o755)).To(Succeed())
			if version != "" {
				Expect(os.WriteFile(filepath.Join(bp, "jre.toml"), []byte("[metadata]\nversion = \""+version+"\"\n"), 0o644)).To(Succeed())
			}
			t.Setenv("CNB_LAYERS_DIR", root)
		}

		newVR := func(contents map[string]string) boot.WebApplicationTypeResolver {
			dir, err := os.MkdirTemp(path, "configuration")
			Expect(err).NotTo(HaveOccurred())
			for name, fileContents := range contents {
				Expect(os.WriteFile(filepath.Join(dir, name), []byte(fileContents), 0o644)).To(Succeed())
			}
			w, err := boot.NewWebApplicationResolver(dir, dir, "")
			Expect(err).NotTo(HaveOccurred())
			return w
		}

		detectWithJava := func(jvmVersion string, contents map[string]string) bool {
			jvmLayers(jvmVersion)
			return newVR(contents).VirtualThreads
		}

		detect := func(contents map[string]string) bool {
			return detectWithJava("21.0.5", contents)
		}

		it("keeps the conservative default when the deployed runtime predates virtual-thread support", func() {
			enabled := map[string]string{"application.properties": "spring.threads.virtual.enabled=true\n"}

			Expect(detectWithJava("17.8.2", enabled)).To(BeFalse())

			jvmLayers("")
			w := newVR(enabled)
			Expect(w.VirtualThreads).To(BeFalse(), "an unresolvable runtime must never reduce the reservation")
			Expect(w.JavaGateNotice).To(ContainSubstring("undetermined"))
		})

		it("is not enabled without application configuration", func() {
			Expect(detect(nil)).To(BeFalse())
		})

		it("is enabled by a literal setting in application.properties", func() {
			Expect(detect(map[string]string{
				"application.properties": "server.port=8080\nspring.threads.virtual.enabled=true\n",
			})).To(BeTrue())
		})

		it("accepts the separator and spelling variants of application.properties", func() {
			for _, contents := range []string{
				"spring.threads.virtual.enabled: true",
				"spring.threads.virtual.enabled:true",
				"spring.threads.virtual.enabled   true ",
				"  spring.threads.virtual.enabled = TRUE",
				"spring.threads.virtual.enabled=yes",
				"spring.threads.virtual.enabled=On",
				"spring.threads.virtual.enabled=1",
				"spring\\.threads\\.virtual\\.enabled=true",
			} {
				Expect(detect(map[string]string{"application.properties": contents})).To(BeTrue(), contents)
			}
		})

		it("honors explicit negative settings in application.properties", func() {
			for _, contents := range []string{
				"spring.threads.virtual.enabled=false",
				"spring.threads.virtual.enabled=off",
				"spring.threads.virtual.enabled=no",
				"spring.threads.virtual.enabled=0",
			} {
				Expect(detect(map[string]string{"application.properties": contents})).To(BeFalse(), contents)
			}
		})

		it("ignores commented out settings in application.properties", func() {
			Expect(detect(map[string]string{
				"application.properties": "#spring.threads.virtual.enabled=true\n! spring.threads.virtual.enabled=true\n",
			})).To(BeFalse())
		})

		it("only recognizes the exact property in application.properties", func() {
			for _, contents := range []string{
				"spring.threads.virtual.enabled=trueish",
				"spring.threads.virtual.enabledx=true",
				"x.spring.threads.virtual.enabled=true",
				"spring.threads.virtual.enabled",
				"spring.threads.virtual.enabled=true # enable virtual threads",
			} {
				Expect(detect(map[string]string{"application.properties": contents})).To(BeFalse(), contents)
			}
		})

		it("applies last declaration wins semantics within application.properties", func() {
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=false\nspring.threads.virtual.enabled=true\n",
			})).To(BeTrue())

			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=true\nspring.threads.virtual.enabled=false\n",
			})).To(BeFalse())
		})

		it("is enabled by a nested mapping in application.yml", func() {
			Expect(detect(map[string]string{
				"application.yml": "server:\n  port: 8080\nspring:\n  threads:\n    virtual:\n      enabled: true\n",
			})).To(BeTrue())
		})

		it("is enabled by a flattened key and value spellings in application.yml", func() {
			for _, contents := range []string{
				"\"spring.threads.virtual.enabled\": true",
				"'spring.threads.virtual.enabled': 'TRUE'",
				"spring.threads.virtual.enabled: yes",
				"spring.threads.virtual.enabled: 1",
			} {
				Expect(detect(map[string]string{"application.yml": contents})).To(BeTrue(), contents)
			}
		})

		it("honors explicit negative settings in application.yml", func() {
			for _, contents := range []string{
				"spring:\n  threads:\n    virtual:\n      enabled: false",
				"spring:\n  threads:\n    virtual:\n      enabled: \"no\"",
				"spring:\n  threads:\n    virtual:\n      enabled: off",
			} {
				Expect(detect(map[string]string{"application.yml": contents})).To(BeFalse(), contents)
			}
		})

		it("ignores profile conditional documents in application.yml", func() {
			Expect(detect(map[string]string{
				"application.yml": "---\nspring:\n  config:\n    activate:\n      on-profile: production\n  threads:\n    virtual:\n      enabled: true\n",
			})).To(BeFalse())

			Expect(detect(map[string]string{
				"application.yml": "---\nspring:\n  profiles: production\n  threads:\n    virtual:\n      enabled: true\n",
			})).To(BeFalse())
		})

		it("keeps unconditional document settings when other documents are profile gated", func() {
			Expect(detect(map[string]string{
				"application.yml": "spring:\n  threads:\n    virtual:\n      enabled: true\n---\nspring:\n  config:\n    activate:\n      on-profile: production\n  threads:\n    virtual:\n      enabled: false\n",
			})).To(BeTrue())
		})

		it("applies later document overrides for unconditional settings in application.yml", func() {
			Expect(detect(map[string]string{
				"application.yml": "---\nspring.threads.virtual.enabled: true\n---\nspring.threads.virtual.enabled: false\n",
			})).To(BeFalse())

			Expect(detect(map[string]string{
				"application.yml": "---\nspring.threads.virtual.enabled: false\n---\nspring.threads.virtual.enabled: true\n",
			})).To(BeTrue())
		})

		it("does not treat active or included profiles as document conditions", func() {
			Expect(detect(map[string]string{
				"application.yml": "spring:\n  profiles:\n    active: development\n  threads:\n    virtual:\n      enabled: true\n",
			})).To(BeTrue())
		})

		it("resolves unrecognizable values in application.yml as not enabled", func() {
			for _, contents := range []string{
				"spring:\n  threads:\n    virtual:\n      enabled: tru3",
				"spring:\n  threads:\n    virtual:\n      enabled: ${VT:false}",
				"spring:\n  threads:\n    virtual:\n      enabled:\n        - true",
				"spring:\n  threads: broken: yaml: [\n",
			} {
				Expect(detect(map[string]string{"application.yml": contents})).To(BeFalse(), contents)
			}
		})

		it("falls back to application.yaml", func() {
			Expect(detect(map[string]string{
				"application.yaml": "spring:\n  threads:\n    virtual:\n      enabled: true\n",
			})).To(BeTrue())
		})

		it("matches java.util.Properties semantics for continuations and escaped keys", func() {
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=tr\\\nue\n",
			})).To(BeTrue())

			Expect(detect(map[string]string{
				"application.properties": "\\u0073pring.threads.virtual.enabled=true\n",
			})).To(BeTrue())
		})

		it("does not strip inline comments from values in application.properties", func() {
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=true # enable virtual threads\n",
			})).To(BeFalse())
		})

		it("lets a declaration with an unusable value settle the outcome instead of deferring to lower precedence files", func() {
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=tru3\n",
				"application.yml":        "spring.threads.virtual.enabled: true\n",
			})).To(BeFalse())

			Expect(detect(map[string]string{
				"application.yml":  "spring.threads.virtual.enabled: tru3\n",
				"application.yaml": "spring.threads.virtual.enabled: true\n",
			})).To(BeFalse())
		})

		it("does not defer to YAML when application.properties holds references the library cannot expand", func() {
			yml := "spring.threads.virtual.enabled: true\n"

			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=false\na=${a}\n",
				"application.yml":        yml,
			})).To(BeFalse())

			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=false\nx=${unclosed\n",
				"application.yml":        yml,
			})).To(BeFalse())

			// an unrelated placeholder does not hide a literal true
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=true\ndb=${DB_URL:jdbc:x}\n",
			})).To(BeTrue())

			// a placeholder as the value is resolved at runtime, so it is unknown here
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=${VT:true}\n",
				"application.yml":        yml,
			})).To(BeFalse())
		})

		it("does not defer to a lower precedence file when a base file cannot be parsed", func() {
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=false\nbroken=\\u12\n",
				"application.yml":        "spring.threads.virtual.enabled: true\n",
			})).To(BeFalse())

			Expect(detect(map[string]string{
				"application.yml":  "spring:\n  threads: [unclosed\n",
				"application.yaml": "spring.threads.virtual.enabled: true\n",
			})).To(BeFalse())
		})

		it("gives application.properties precedence over application.yml", func() {
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=false\n",
				"application.yml":        "spring.threads.virtual.enabled: true\n",
			})).To(BeFalse())

			Expect(detect(map[string]string{
				"application.properties": "server.port=8080\n",
				"application.yml":        "spring.threads.virtual.enabled: true\n",
				"application.yaml":       "spring.threads.virtual.enabled: false\n",
			})).To(BeTrue())
		})

		it("keeps the default thread count on JVMs without virtual thread support", func() {
			contents := map[string]string{"application.properties": "spring.threads.virtual.enabled=true\n"}

			for _, jvmVersion := range []string{"1.8.0_402", "11.0.24", "17.0.9", "20.0.2"} {
				Expect(detectWithJava(jvmVersion, contents)).To(BeFalse(), jvmVersion)
			}

			for _, jvmVersion := range []string{"21.0.4", "24.0.0"} {
				Expect(detectWithJava(jvmVersion, contents)).To(BeTrue(), jvmVersion)
			}
		})

		it("treats a mention in any profile-specific configuration file as unknown", func() {
			// An unrelated profile file must not affect the decision.
			Expect(detect(map[string]string{
				"application.properties":            "spring.threads.virtual.enabled=true\n",
				"application-production.properties": "server.port=8443\n",
			})).To(BeTrue())

			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=true\n",
				"application-dev.yml":    "spring:\n  threads:\n    virtual:\n      enabled: false\n",
			})).To(BeFalse())

			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=true\n",
				"application-prod.yaml":  "spring.threads.virtual.enabled: true\n",
			})).To(BeFalse())

			// Mentions inside profile-gated documents of a profile file count as well.
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=true\n",
				"application-extra.yml":  "---\nspring:\n  config:\n    activate:\n      on-profile: metrics\n  threads:\n    virtual:\n      enabled: false\n",
			})).To(BeFalse())

			// A mention only found in a profile file disables even though the base files stay silent.
			Expect(detect(map[string]string{
				"application-dev.properties": "spring.threads.virtual.enabled=true\n",
			})).To(BeFalse())

			// Anything that cannot be inspected counts as unknown too.
			Expect(detect(map[string]string{
				"application.properties": "spring.threads.virtual.enabled=true\n",
				"application-broken.yml": "spring:\n  threads: [\n",
			})).To(BeFalse())
		})
	})
}
