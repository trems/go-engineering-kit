# tests/behavioral_review_lib.sh - build and checkout-integrity helpers for
# tests/test_behavioral_review.sh. Sourced after tests/lib.sh, not executed.

# br_build_fresh_gek <kit_root> <scratch_dir>: always compiles ./kit/cmd/gek
# into <scratch_dir>/gek (never touching or executing <kit_root>/bin/gek) and
# sets GEK and FRESH_GEK_VERSION. Returns 2 on any build/version setup error.
br_build_fresh_gek() {
	_kit_root=$1
	_scratch=$2
	GEK="$_scratch/gek"
	if ! (cd "$_kit_root" && go build -o "$GEK" ./kit/cmd/gek); then
		echo "SETUP ERROR: failed to build gek" >&2
		return 2
	fi
	run_capture _gek_ver_out _gek_ver_rc "$GEK" version
	if [ "$_gek_ver_rc" != "0" ]; then
		echo "SETUP ERROR: freshly built gek failed version check (exit $_gek_ver_rc)" >&2
		return 2
	fi
	FRESH_GEK_VERSION=$(printf '%s\n' "$_gek_ver_out" | head -n 1)
	if [ -z "$FRESH_GEK_VERSION" ]; then
		echo "SETUP ERROR: freshly built gek printed empty version" >&2
		return 2
	fi
	return 0
}

# br_checkout_status_begin <kit_root> <work_dir>: snapshots pre-replay git
# status. Marks CHECKOUT_IS_ARCHIVE=1 only when .git is absent at <kit_root>
# and git rev-parse --show-toplevel either reports "not a git repository" or
# resolves to an enclosing parent repository rather than <kit_root> itself.
br_checkout_status_begin() {
	_kit_root=$1
	_work=$2
	STATUS_BEFORE="$_work/status-before.txt"
	STATUS_BEFORE_ERR="$_work/status-before.err"
	STATUS_AFTER="$_work/status-after.txt"
	STATUS_AFTER_ERR="$_work/status-after.err"
	STATUS_BEFORE_RC=0
	STATUS_AFTER_RC=0
	CHECKOUT_IS_ARCHIVE=0

	if [ ! -e "$_kit_root/.git" ] && [ ! -L "$_kit_root/.git" ]; then
		run_capture _rev_out _rev_rc env LC_ALL=C git -C "$_kit_root" rev-parse --show-toplevel
		if [ "$_rev_rc" != "0" ]; then
			case "$_rev_out" in
			*"not a git repository"*)
				CHECKOUT_IS_ARCHIVE=1
				;;
			esac
		else
			_phys_kit=$(CDPATH= cd -P -- "$_kit_root" 2>/dev/null && pwd -P)
			_phys_top=$(CDPATH= cd -P -- "$_rev_out" 2>/dev/null && pwd -P)
			if [ -n "$_phys_kit" ] && [ -n "$_phys_top" ] && [ "$_phys_top" != "$_phys_kit" ]; then
				CHECKOUT_IS_ARCHIVE=1
			fi
		fi
	fi

	if [ "$CHECKOUT_IS_ARCHIVE" = "0" ]; then
		if git -C "$_kit_root" status --porcelain >"$STATUS_BEFORE" 2>"$STATUS_BEFORE_ERR"; then
			STATUS_BEFORE_RC=0
		else
			STATUS_BEFORE_RC=$?
		fi
	fi
}

# br_checkout_status_verify <kit_root> <work_dir>: verifies post-replay git
# status matches pre-replay. Fails explicitly on either git status failure;
# reports source archives as UNAVAILABLE (never PASS).
br_checkout_status_verify() {
	_kit_root=$1
	_work=$2
	t "replay does not mutate kit checkout"
	if [ "$CHECKOUT_IS_ARCHIVE" = "1" ]; then
		printf '  UNAVAILABLE %s (source archive: no git metadata; checkout integrity not verified)\n' "$CURRENT"
		return 0
	fi
	if git -C "$_kit_root" status --porcelain >"$STATUS_AFTER" 2>"$STATUS_AFTER_ERR"; then
		STATUS_AFTER_RC=0
	else
		STATUS_AFTER_RC=$?
	fi
	if [ "$STATUS_BEFORE_RC" != "0" ] && [ "$STATUS_AFTER_RC" != "0" ]; then
		fail "both pre-replay (exit $STATUS_BEFORE_RC) and post-replay (exit $STATUS_AFTER_RC) git status failed"
	elif [ "$STATUS_BEFORE_RC" != "0" ]; then
		fail "pre-replay git status failed (exit $STATUS_BEFORE_RC): $(cat "$STATUS_BEFORE_ERR")"
	elif [ "$STATUS_AFTER_RC" != "0" ]; then
		fail "post-replay git status failed (exit $STATUS_AFTER_RC): $(cat "$STATUS_AFTER_ERR")"
	elif diff -u "$STATUS_BEFORE" "$STATUS_AFTER" >"$_work/status.diff" 2>&1; then
		ok
	else
		fail "kit checkout git status changed: $(cat "$_work/status.diff")"
	fi
}
