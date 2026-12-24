#!/usr/bin/env bash
# Runs one command with the model router of the running durin in a given mode, then puts the
# mode back.
# Usage: bash scripts/with-model-mode.sh default|fake <command> [args...]
#
# The scripted suites (make test-safety, make test-durability) need router mode fake, and the
# default deploy runs router mode default. This wrapper reads the deployed mode, switches with
# make model-mode when it differs, runs the command, and switches back on exit, also after a
# failure or Ctrl-C. The exit code is the command's.
#
# A switch restarts durin, so make model-mode refuses it while a refund is open. When the
# switch before the command is refused the command does not run and the exit code is 1. When
# the switch back is refused the mode stays, and a line says how to put it back.
#
# Compatible with macOS /bin/bash 3.2.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

WANT="${1:-}"
case "$WANT" in
default | fake) shift ;;
*)
	echo "with-model-mode: usage: with-model-mode.sh default|fake <command> [args...]"
	exit 2
	;;
esac
if [ "$#" -eq 0 ]; then
	echo "with-model-mode: no command given"
	exit 2
fi

K="kubectl --context kind-durin"
if ! HAVE="$($K -n durin-system get configmap durin-config -o jsonpath='{.data.MODELROUTER_MODE}' 2>/dev/null)"; then
	echo "with-model-mode: ConfigMap durin-system/durin-config is unreadable. Is the cluster up (make up)?"
	exit 1
fi
SWITCHED=0

restore() {
	trap ':' INT TERM
	if [ "$SWITCHED" = "1" ]; then
		if ! make --no-print-directory model-mode "MODE=${HAVE}"; then
			echo "with-model-mode: the router mode is still ${WANT}. Run make model-mode MODE=${HAVE} when no refund is open."
		fi
	fi
}
trap restore EXIT
trap 'exit 130' INT TERM

if [ "$HAVE" != "$WANT" ]; then
	case "$HAVE" in
	default | fake) ;;
	*)
		echo "with-model-mode: durin-config has MODELROUTER_MODE=${HAVE:-<unset>}, expected default or fake. Run make deploy."
		exit 1
		;;
	esac
	if ! make --no-print-directory model-mode "MODE=${WANT}"; then
		echo "with-model-mode: could not switch the router mode to ${WANT}, the command was not run"
		exit 1
	fi
	SWITCHED=1
fi

"$@"
exit $?
