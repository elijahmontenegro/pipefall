package parts

// RestorePrefix opens the one line a restore's first part says in place of
// the record, when the record is late or cannot be made. Pipefall 0.3 and
// before also opened each part of a restore with it, as a label.
const RestorePrefix = "[Your own record up to this compaction, restored by pipefall"

// RestoreLate and RestoreFailed open the line a restore's first part says in
// place of the record: it was not ready in time, or it could not be made.
const (
	RestoreLate   = RestorePrefix + ": not ready in time.]"
	RestoreFailed = RestorePrefix + ": it could not be made.]"
)
