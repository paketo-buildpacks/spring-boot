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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/buildpacks/libcnb"
	"github.com/paketo-buildpacks/libpak"
	"github.com/paketo-buildpacks/libpak/bard"
	"github.com/paketo-buildpacks/libpak/sherpa"
)

type WebApplicationType struct {
	LayerContributor libpak.LayerContributor
	Logger           bard.Logger
	Resolver         WebApplicationTypeResolver
}

const (
	// Default values contributed to BPL_JVM_THREAD_COUNT and consumed by the JVM memory calculator.
	// 50 is used for non-web and reactive applications, and for servlet applications that serve
	// requests on virtual threads, where far fewer platform threads have to be accounted for.
	reducedThreadCount = "50"

	// Servlet applications on platform threads are sized for the default Tomcat maximum.
	servletThreadCount = "250"
)

func NewWebApplicationType(applicationPath string, resolver WebApplicationTypeResolver) (WebApplicationType, error) {
	files, err := sherpa.NewFileListing(applicationPath)
	if err != nil {
		return WebApplicationType{}, fmt.Errorf("unable to create file listing for %s\n%w", applicationPath, err)
	}

	expected := make(map[string]interface{}, 1)
	expected["files"] = calculateHash(files)
	// the JVM version can change while the application files do not, so the decision is part of the key
	if resolver.VirtualThreads {
		expected["virtual-threads"] = true
	}

	contributor := libpak.NewLayerContributor(
		"Web Application Type",
		expected,
		libcnb.LayerTypes{
			Launch: true,
		},
	)
	return WebApplicationType{
		LayerContributor: contributor,
		Resolver:         resolver,
	}, nil
}

func calculateHash(files []sherpa.FileEntry) string {
	hash := sha256.New()

	for _, file := range files {
		hash.Write([]byte(file.Path + file.Mode + file.SHA256 + "\n"))
	}

	return hex.EncodeToString(hash.Sum(nil))
}

func (w WebApplicationType) Contribute(layer libcnb.Layer) (libcnb.Layer, error) {
	w.LayerContributor.Logger = w.Logger

	return w.LayerContributor.Contribute(layer, func() (libcnb.Layer, error) {
		threadCount := reducedThreadCount

		switch w.Resolver.Resolve() {
		case None:
			w.Logger.Body("Non-web application detected")
		case Reactive:
			w.Logger.Body("Reactive web application detected")
		case Servlet:
			threadCount = servletThreadCount
			w.Logger.Body("Servlet web application detected")

			if w.Resolver.VirtualThreads {
				threadCount = reducedThreadCount
				w.Logger.Body("Virtual threads enabled, reducing thread count")
			} else if w.Resolver.JavaGateNotice != "" {
				w.Logger.Body(w.Resolver.JavaGateNotice)
			}
		}

		layer.LaunchEnvironment.Default("BPL_JVM_THREAD_COUNT", threadCount)

		return layer, nil
	})
}

func (WebApplicationType) Name() string {
	return "web-application-type"
}
