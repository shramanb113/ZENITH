// Package winrecurse turns on fsnotify's subtree watches on Windows.
//
// Windows refuses to rename or move a folder while any handle is open beneath
// it, so one watch per subfolder (what the other platforms use) stops the user
// from renaming folders for as long as a watcher runs. A subtree watch holds one
// handle, on the root itself. fsnotify implements them (a path ending in
// `\...`) but keeps them behind an unexported switch, reached here with
// go:linkname.
//
// Import it for its side effect from a program that watches folders; libraries
// must not. Without it, or if an fsnotify upgrade renames the switch, the
// crawler notices and watches each folder instead.
package winrecurse
