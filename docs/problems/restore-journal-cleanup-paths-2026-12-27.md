# Recovery must derive all cleanup paths from the selected store

The unpublished swap journal checks three live paths but uses recorded staging and backup paths directly for rollback and cleanup. An unrelated directory could be mistaken for staged partitions. An unknown phase also selects rollback. Reject inconsistent journals before touching any files. Only the boot caller's fixed staging layout is supported. Test on disposable fixtures, preserving unrelated files, the original state and the journal on refusal.

A second disposable test moved the original backup aside after a failed reopen. Rollback removed the installed state before discovering that the original backup was missing. Preserve the installed state until an identified backup replaces it atomically. This does not establish recovery from arbitrary damage to the database or sidecars.
