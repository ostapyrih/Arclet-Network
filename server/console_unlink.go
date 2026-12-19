package main

import (
	"context"
	"database/sql"
)

// The browser identifies the console, not an account or a player slot. Resolve
// the authenticated owner's slot under the same console lock used by pairing.
func unlinkFromWeb(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	var device []byte
	if in.Console < 1 {
		return errDenied
	}
	if err := tx.QueryRowContext(ctx, `SELECT c.device,p.slot FROM consoles c
 JOIN profile_links p ON p.device=c.device AND p.account_id=c.owner_id
 WHERE c.number=$1 AND c.owner_id=$2 FOR UPDATE OF c`, in.Console, uid).Scan(&device, &in.Slot); err != nil {
		return err
	}
	switch in.Action {
	case "inspect":
		return unlink(ctx, tx, uid, device, "links", in, out)
	case "confirm":
		// Also invalidate prior approvals for this ID on other slots of this device.
		if _, err := tx.ExecContext(ctx, "DELETE FROM pair_requests WHERE device=$1 AND approved_by=$2", device, uid); err != nil {
			return err
		}
		return unlink(ctx, tx, uid, device, "detach", in, out)
	default:
		return errDenied
	}
}
