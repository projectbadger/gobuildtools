# Go build tools

Helper functions for building Golang applications.

## Install

Add to a project with:
```shell
go get -tool github.com/projectbadger/gobuildtools@latest
```

This adds the tools to go.mod as a golang tool, so that it can be run as:
```shell
go tool gobuildtools ...
```

## Build

Included `gobuildtools` help:
```shell
go run github.com/projectbadger/gobuildtools@latest -h
Usage of gobuildtools:
  -build-all
        Build all supported architectures
  -build-one
        Build a single binary, OS and arch specified by -goos and -goarch arguments, which default to the users current build environment
  -build-path string
        Build path (Default: .)
  -clean
        Remove build files
  -company string
        Define owner company of the package
  -enable-cgo
        Enable CGO for building
  -generate string
        Generate files from a specific script
  -generate-all
        Generate all files in this repository
  -goarch string
        Define GOARCH for build
  -goos string
        Define GOOS for build
  -log-level string
        Log level. (Default: error)
  -name string
        Define specific app name for building
  -output string
        Define build output file or directory. (Default: ./{name}-{os}-{arch})
  -print-app-version
        Print app version and exit
  -windows-icon-path string
        Path to the icon.ico file for building windows binary
```

To generate all code from `go:generate` tags, add argument `-generate-all`:
```shell
go run scripts/build.go -generate-all
```
This effectively runs `go generate ./...` before other commands.

To build a single binary, add a flag `-build-one`. OS and architecture can be specified with `-goos` and `-goarch` arguments, thich default to the users current environment:
```shell
go run scripts/build.go -build-one
go run scripts/build.go -build-one -goos linux -goarch amd64
```

To build binaries for all environments at once, provide the flag `-build-all`:
```shell
go run scripts/build.go -build-all
```

To generate the code before building the binaries, you can specify both flags at once:
```shell
go run scripts/build.go -build-all -generate-all
go run scripts/build.go -build-one -generate-all
```

### Cleanup
To remove the built binaries, run with the flag `-clean`:
```shell
go run scripts/build.go -clean # Removes all the binaries
go run scripts/build.go -generate-all -clean # Generates the code and removes the binaries
go run scripts/build.go -generate-all -build-one -clean # Removes the binaries, generates the code and builds a single binary 
```

### Windows-specific build flags

If there is an `icon.ico` file placed in the root of the repository, in the `assets/` dir, in `scripts/gen/`, or specified with `-windows-icon-path`, the built binary for Windows will have that icon when viewed in Windows.

### App version
To show the app version with the build script, run:
```shell
go run scripts/build.go -print-app-version
```
It will show the latest tag with 8 characters of last commit in the format `{last git tag}-{last commit}`. If the last tag is on the last commit, the app returns only `{last git tag}`.