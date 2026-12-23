package winrecurse

import _ "unsafe" // for go:linkname

//go:linkname fsnotifyEnableRecurse github.com/fsnotify/fsnotify.enableRecurse
var fsnotifyEnableRecurse bool

func init() { Enable(true) }

// Enable sets the switch. Watchers created afterwards see the new value. It is
// exported for tests of the behaviour without it.
func Enable(on bool) { fsnotifyEnableRecurse = on }
