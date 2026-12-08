#!/bin/sh
# Installs pipefall on macOS or Linux from its GitHub releases, for an
# account where Claude Code can't load plugins:
#
#   curl -fsSL https://github.com/elijahmontenegro/pipefall/releases/latest/download/install.sh | sh
#
# It downloads the release index, RELEASES, and checks its signature by
# pipefall's release key, which this script carries (with openssl, or perl
# where openssl can't check Ed25519, as on macOS). It chooses a release from
# the index, downloads the binary for this machine, checks it against the
# index's SHA-256, and runs `pipefall install`. That puts the binary in
# pipefall's own folder (~/.claude/pipefall, or under CLAUDE_CONFIG_DIR), its
# hooks in your settings.json, its skill in your skills folder, and a link at
# ~/.local/bin/pipefall. Nothing else on the machine changes; no shell
# startup file is touched.
#
# PIPEFALL_VERSION chooses the release: latest (the default), stable (the
# newest a week old or more), or a version such as 0.3.0, which is installed
# even over a newer one. A withdrawn release is never installed.
set -eu

# pipefall's release key, base64 of its 32 bytes, as internal/update/key.go
# carries it. Empty until the first release: until then this installs
# nothing.
key='0KAXHbLr9mn0KiOccq0N5cBR3YNYHLfhNiXj3HByoV0='

base=${PIPEFALL_RELEASES:-https://github.com/elijahmontenegro/pipefall/releases}
want=${PIPEFALL_VERSION:-latest}
want=${want#v}

fail() {
	echo "pipefall: $*" >&2
	exit 1
}
[ -n "$key" ] || fail "this installer carries no release key yet, so it can't check a release's signature, and installs nothing"

case $(uname -s) in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) fail "on Windows, use install.ps1" ;;
esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) fail "there is no build for $(uname -m)" ;;
esac
file=pipefall-$os-$arch

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$1" -o "$2"
	else
		wget -q "$1" -O "$2"
	fi
}

# verify checks that $2 is the release key's Ed25519 signature of $1.
verify() {
	printf -- '-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA%s\n-----END PUBLIC KEY-----\n' "$key" >"$tmp/key.pem"
	if command -v openssl >/dev/null 2>&1 && openssl pkey -pubin -in "$tmp/key.pem" -noout >/dev/null 2>&1; then
		openssl pkeyutl -verify -pubin -inkey "$tmp/key.pem" -rawin -in "$1" -sigfile "$2" >/dev/null 2>&1
		return
	fi
	command -v perl >/dev/null 2>&1 || fail "neither openssl nor perl here can check an Ed25519 signature"
	cat >"$tmp/verify.pl" <<'PERL'
# Ed25519 verification (RFC 8032), as Go's crypto/ed25519 does it:
# perl verify.pl KEY_BASE64 MESSAGE_FILE SIGNATURE_FILE exits 0 when the
# signature is good.
use strict;
use warnings;
use Math::BigInt try => 'GMP';
use Digest::SHA qw(sha512);
use MIME::Base64 qw(decode_base64);
my ($keytext, $msgfile, $sigfile) = @ARGV;
sub slurp { open my $f, '<:raw', $_[0] or exit 1; local $/; my $d = <$f>; close $f; return $d }
my ($pub, $msg, $sig) = (decode_base64($keytext), slurp($msgfile), slurp($sigfile));
exit 1 unless length($pub) == 32 && length($sig) == 64;
sub n { Math::BigInt->new($_[0]) }
my $p = n(2)->bpow(255)->bsub(19);
my $L = n(2)->bpow(252)->badd('27742317777372353535851937790883648493');
sub mulm { $_[0]->copy->bmul($_[1])->bmod($p) }
sub addm { $_[0]->copy->badd($_[1])->bmod($p) }
sub subm { $_[0]->copy->bsub($_[1])->bmod($p) }
sub powm { $_[0]->copy->bmodpow($_[1], $p) }
sub inv  { powm($_[0], $p->copy->bsub(2)) }
my $d  = mulm(n(-121665), inv(n(121666)));
my $d2 = mulm($d, n(2));
my $I  = powm(n(2), $p->copy->bsub(1)->brsft(2));
sub le2int { Math::BigInt->from_hex('0x' . unpack('H*', scalar reverse $_[0])) }
sub int2le { my $h = $_[0]->as_hex; $h =~ s/^0x//; return scalar reverse pack('H*', ('0' x (64 - length $h)) . $h) }
sub decode {
	my $y = le2int($_[0]);
	my $sign = $y->copy->brsft(255);
	$y->bmod(n(2)->bpow(255));
	return undef if $y->bcmp($p) >= 0;
	my $y2 = mulm($y, $y);
	my $x2 = mulm(subm($y2, n(1)), inv(addm(mulm($d, $y2), n(1))));
	my $x = powm($x2, $p->copy->badd(3)->brsft(3));
	$x = mulm($x, $I) unless subm(mulm($x, $x), $x2)->is_zero;
	return undef unless subm(mulm($x, $x), $x2)->is_zero;
	return undef if $x->is_zero && $sign->is_one;
	$x = subm(n(0), $x) if ($x->is_odd ? 1 : 0) != ($sign->is_one ? 1 : 0);
	return [$x, $y, n(1), mulm($x, $y)];
}
sub padd {
	my ($P, $Q) = @_;
	my $A = mulm(subm($P->[1], $P->[0]), subm($Q->[1], $Q->[0]));
	my $B = mulm(addm($P->[1], $P->[0]), addm($Q->[1], $Q->[0]));
	my $C = mulm(mulm($P->[3], $d2), $Q->[3]);
	my $D = mulm(mulm($P->[2], n(2)), $Q->[2]);
	my ($E, $F, $G, $H) = (subm($B, $A), subm($D, $C), addm($D, $C), addm($B, $A));
	return [mulm($E, $F), mulm($G, $H), mulm($F, $G), mulm($E, $H)];
}
sub smul {
	my ($k, $P) = @_;
	my $R = [n(0), n(1), n(1), n(0)];
	(my $bits = $k->as_bin) =~ s/^0b//;
	for my $bit (split //, $bits) {
		$R = padd($R, $R);
		$R = padd($R, $P) if $bit;
	}
	return $R;
}
sub encode {
	my $zi = inv($_[0][2]);
	my ($x, $s) = (mulm($_[0][0], $zi), int2le(mulm($_[0][1], $zi)));
	substr($s, 31, 1) = chr(ord(substr($s, 31, 1)) | 0x80) if $x->is_odd;
	return $s;
}
my $B = decode(int2le(mulm(n(4), inv(n(5))))) or exit 1;
my $A = decode($pub) or exit 1;
my ($R, $S) = (substr($sig, 0, 32), le2int(substr($sig, 32, 32)));
exit 1 if $S->bcmp($L) >= 0;
my $k = le2int(sha512($R . $pub . $msg))->bmod($L);
my $negA = [subm(n(0), $A->[0]), $A->[1], $A->[2], subm(n(0), $A->[3])];
exit(encode(padd(smul($S, $B), smul($k, $negA))) eq $R ? 0 : 1);
PERL
	perl "$tmp/verify.pl" "$key" "$1" "$2"
}

fetch "$base/latest/download/RELEASES" "$tmp/RELEASES"
fetch "$base/latest/download/RELEASES.sig" "$tmp/RELEASES.sig"
verify "$tmp/RELEASES" "$tmp/RELEASES.sig" || fail "the release index isn't signed with pipefall's release key"
[ "$(head -n 1 "$tmp/RELEASES")" = "pipefall releases 1" ] || fail "the release index is in a form this installer doesn't read"

# The release: newest, newest a week old, or the one asked for; never one
# withdrawn, nor one without a binary for this machine.
chosen=$(awk -v want="$want" -v file="$file" -v now="$(date +%s)" '
function newer(a, b,    x, y, xa, ya, i) {
	split(a, x, "-"); split(b, y, "-")
	split(x[1], xa, "."); split(y[1], ya, ".")
	for (i = 1; i <= 3; i++) if (xa[i] + 0 != ya[i] + 0) return xa[i] + 0 > ya[i] + 0
	if ((2 in x) != (2 in y)) return !(2 in x)
	return x[2] > y[2]
}
$1 == "release" { published[$2] = $3; withdrawn[$2] = ($4 == "withdrawn") }
$1 == "file" && $3 == file { sum[$2] = $4 }
END {
	if (want != "latest" && want != "stable") {
		if ((want in sum) && (want in published) && !withdrawn[want]) print want, sum[want]
		exit
	}
	best = ""
	for (v in published) {
		if (withdrawn[v] || !(v in sum)) continue
		if (want == "stable" && now - published[v] < 604800) continue
		if (best == "" || newer(v, best)) best = v
	}
	if (best != "") print best, sum[best]
}' "$tmp/RELEASES")
[ -n "$chosen" ] || fail "the release index has no release $want for $os/$arch, or it is withdrawn"
version=${chosen% *}
sum=${chosen#* }

fetch "$base/download/v$version/$file" "$tmp/$file"
if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$tmp/$file" | awk '{ print $1 }')
else
	got=$(shasum -a 256 "$tmp/$file" | awk '{ print $1 }')
fi
[ "$got" = "$sum" ] || fail "$file of $version doesn't match the release index's checksum"

chmod +x "$tmp/$file"
case $want in
latest | stable) "$tmp/$file" install ;;
*) "$tmp/$file" install --exact ;;
esac
