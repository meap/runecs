// Copyright (c) Petr Reichl and affiliates. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"runtime/debug"
	"strings"

	"github.com/meap/runecs/cmd"
	"golang.org/x/mod/semver"
)

const missingVersion = "No version provided"

var (
	version   = missingVersion
	commit    = "No commit provided"
	buildTime = "No build timestamp provided"
)

func main() {
	cmd.SetVersion(&cmd.Version{
		Version:   releaseVersion(),
		Commit:    commit,
		BuildTime: buildTime,
	})

	cmd.Execute()
}

func releaseVersion() string {
	if version != missingVersion {
		return version
	}

	buildInfo, ok := debug.ReadBuildInfo()
	if !ok || !isReleaseTag(buildInfo.Main.Version) {
		return missingVersion
	}

	return strings.TrimPrefix(buildInfo.Main.Version, "v")
}

func isReleaseTag(tag string) bool {
	return semver.IsValid(tag) && semver.Prerelease(tag) == "" && semver.Build(tag) == ""
}
