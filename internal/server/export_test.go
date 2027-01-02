package server

import "maps"

// RoutePatterns lists every route the server registers, for the test that goes
// through all of them: http.ServeMux cannot list its own.
func RoutePatterns() []string {
	var patterns []string
	for _, rt := range (&Server{}).routes(nil) {
		patterns = append(patterns, rt.pattern)
	}
	return patterns
}

// CarlaRoutes is a copy of the list of routes open to Carla.
func CarlaRoutes() map[string]bool { return maps.Clone(carlaRoutes) }
