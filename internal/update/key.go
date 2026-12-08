package update

// PublicKey is pipefall's release key: the public half of the Ed25519 key
// that signs each release's index, base64 of its 32 bytes. install.sh and
// install.ps1 carry the same text, and a release is made only when all
// three hold the key that signs it (tools/releases make). The private half
// is kept outside any repository.
//
// With no key, as tests set it, the updater installs nothing: it has nothing
// to check a release against. Tests make keys of their own.
var PublicKey = "0KAXHbLr9mn0KiOccq0N5cBR3YNYHLfhNiXj3HByoV0="
