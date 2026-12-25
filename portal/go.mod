module nasportal

go 1.26.8

toolchain go1.26.11

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/GehirnInc/crypt v0.0.0-20230320061759-8cc1b52080c5
	github.com/openwall/yescrypt-go v1.0.0
	rsc.io/qr v0.2.0
)

require (
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/image v0.48.0
)

ignore ./web/node_modules

ignore ./run
