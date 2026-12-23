/*
Copyright 2021. Netris, Inc.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package networkinterface

import (
	"strings"

	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/netriswebapi/v2/types/port"
)

func findExtensionByName(name string, clientset *api.Clientset) (*port.PortExtension, bool) {
	extensions, err := clientset.Port().GetExtenstion()
	if err != nil {
		return nil, false
	}

	for _, extension := range extensions {
		if extension.Name == name {
			return extension, true
		}
	}

	return nil, false
}

// portName is a port's own name. Once a port joins a LAG the controller
// lists it as "swp13s0[in: agg3]"; the name the configuration gives is the
// part before the bracket.
func portName(p string) string {
	if i := strings.Index(p, "["); i >= 0 {
		return strings.TrimSpace(p[:i])
	}
	return p
}
