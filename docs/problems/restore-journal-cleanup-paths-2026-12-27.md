# Recovery must derive all cleanup paths from the selected store

The unpublished swap journal checks three live paths but uses recorded staging and backup paths directly for rollback and cleanup. An unrelated directory could be mistaken for staged partitions. An unknown phase also selects rollback. Reject inconsistent journals before touching any files. Only the boot caller's fixed staging layout is supported. Test on disposable fixtures, preserving unrelated files, the original state and the journal on refusal.

A second disposable test moved the original backup aside after a failed reopen. Rollback removed the installed state before discovering that the original backup was missing. Preserve the installed state until an identified backup replaces it atomically. This does not establish recovery from arbitrary damage to the database or sidecars.

The live-handle regression returned install at sequence 7 with no notes table. The normal reopen interpreted its own pending journal as an interrupted boot. A separate regression covers an orphan backup beside missing live state. Catalog startup also accepted future schema and run-memory markers, a removed schema row and a missing metadata table. Both defects confuse opening existing state with creating or recovering it. Separate active swap verification from startup recovery and validate catalog identity before changing it. Physical crash durability remains unproved.

The full store suite on December 28 found an empty receipt position map.
The guard still inspected the recovery wrapper after receipt operations
moved to openStoreAfterRecovery. Check the public entry, require the wrapper
to recover before delegating and forbid schema writes there, then retain
the read, marker and receipt ordering assertion on the actual helper.
