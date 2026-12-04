//go:build windows

package main

import "golang.org/x/sys/windows/registry"

func init() {
	installedFonts = func() []string {
		var names []string
		for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
			k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			if v, err := k.ReadValueNames(-1); err == nil {
				names = append(names, v...)
			}
			k.Close()
		}
		out := fontNamesFromRegistryValueNames(names)
		if len(out) == 0 {
			return uniqueSortedFonts(fallbackFonts)
		}
		return withArial(out)
	}
}
