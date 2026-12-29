package checks

import "github.com/orbelhq/conformance/program"

// cacheActivation proves that a project has no cache until `orbel add cache` gave it one.
func cacheActivation() []Check {
	return []Check{
		{Says: "refuses to start with a cache that is not enabled, and gives the command",
			Rules: []string{"R4", "K19"}, Step: 7,
			Run: onCacheWitness(startRefusal{says: []string{"orbel add cache"}}.check)},
		{Says: "refuses to start without the table of the cache, and gives the command that writes it",
			Rules: []string{"R4", "K18"}, Step: 7,
			Run: onCacheWitness(refusesWithoutMigrationOf(
				"cache", startRefusal{program.Settings{"CACHE_STORE": "database"}, []string{"orbel add cache"}},
			))},
	}
}
