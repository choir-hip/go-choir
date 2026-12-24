package main

// vmctl finds this capability by a type assertion (vmctl releaseContentReader):
// without it every release id would silently be other content, and a deploy that
// changes nothing in the guest would restart every computer.
var _ interface{ ReleaseContentKey(string) string } = (*vmManagerAdapter)(nil)
