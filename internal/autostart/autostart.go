// Package autostart runs a command whenever the user logs in. It works on
// Windows and macOS.
package autostart

// BundleID identifies the macOS app. macOS ties the permission to use the local
// network to it, so it must stay the same. It is also in build/macos/Info.plist.
const BundleID = "com.github.kpfaulkner.tapo"
