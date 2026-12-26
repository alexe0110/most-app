// Package fileinfo writes what platform/convert found in a file for people: the
// «О файле» screen (Render), the same list as a text file (Plain, named by ListName)
// and the summary of a cleaning (CleanedSummary). The bots show one screen, so its
// labels, values, layout and Russian texts live here. Pure: a convert.FileInfo in,
// text out.
//
// Not here, because it is each bot's own: buttons, the names of the user's files and
// of the cleaned copies, whether a file can be cleaned and why not, refusals and
// failures.
package fileinfo
