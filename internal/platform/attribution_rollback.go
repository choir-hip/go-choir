package platform

// AttributionRollbackSQL are the statements a person runs on the CORPUS
// database to remove every row the attribution writer wrote (after a revert, if
// the rows are unwanted). They touch only the two edge kinds and the two object
// kinds, for every owner. Nothing a capture needs is in them. They live here,
// beside the corpus database code, because the guest store's writer guard
// (internal/store TestOnlyMaintainedWritersTouchOgObjects) skips this package:
// they are never run against a guest store.
var AttributionRollbackSQL = []string{
	`DELETE FROM og_edges WHERE kind IN ('relayed_by','published_by')`,
	`DELETE FROM og_objects WHERE object_kind IN ('choir.attribution','choir.attribution_node')`,
}
