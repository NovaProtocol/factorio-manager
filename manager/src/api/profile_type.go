package api

import "github.com/OpenFactorioServerManager/factorio-server-manager/profile"

func profileKind(name string) string {
	meta, err := profile.LoadMeta(profile.PathsFor(name))
	if err != nil {
		return profile.TypeMulti
	}
	return meta.Kind()
}

func activeProfileKind() string {
	if !hasActiveProfile() {
		return ""
	}
	return profileKind(activeProfile().Name)
}

func activeProfileIsSingle() bool {
	return activeProfileKind() == profile.TypeSingle
}
