package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

var (
	defaultCompany          = "User"
	goOSList       []string = []string{
		"linux",
		"windows",
		"darwin",
	}
	goArchList []string = []string{
		"amd64",
		"arm",
		"arm64",
	}

	flagGoos      = flag.String("goos", "", "Define GOOS for build")
	flagGoarch    = flag.String("goarch", "", "Define GOARCH for build")
	flagOutput    = flag.String("output", "", "Define build output file or directory. (Default: ./{name}-{os}-{arch})")
	flagBuildAll  = flag.Bool("build-all", false, "Build all supported architectures")
	flagBuildOne  = flag.Bool("build-one", false, "Build a single binary, OS and arch specified by -goos and -goarch arguments, which default to the users current build environment")
	flagClean     = flag.Bool("clean", false, "Remove build files")
	flagBuildPath = flag.String("build-path", "", "Build path (Default: .)")

	flagGenerateAll     = flag.Bool("generate-all", false, "Generate all files in this repository")
	flagGenerate        = flag.String("generate", "", "Generate files from a specific script")
	flagLogLevel        = flag.String("log-level", "", "Log level. (Default: error)")
	flagAppName         = flag.String("name", "", "Define specific app name for building")
	flagCompany         = flag.String("company", "", "Define owner company of the package")
	flagEnableCGo       = flag.Bool("enable-cgo", false, "Enable CGO for building")
	flagWindowsIconPath = flag.String("windows-icon-path", "", "Path to the icon.ico file for building windows binary")

	flagPrintAppVersion = flag.Bool("print-app-version", false, "Print app version and exit")

	regexGoModName = regexp.MustCompile("module *([a-zA-Z0-9_/.-]+)")
)

func main() {
	flag.Parse()
	setupLog()
	checkFlags()

	// Remove built binaries
	checkAndClean()

	name, err := getNameFromGoMod()
	slog.Debug("getNameFromGoMod", "name", name, "error", err)

	// Generate files
	if isGenerate() {
		if flagGenerateAll != nil && *flagGenerateAll {
			generateAll()
		} else {
			generateSpecific()
		}
	}

	err = runBuild()
	if err != nil {
		slog.Error("error building", "command", "runBuild", "error", err)
	}
}

func isGenerate() bool {
	return (flagGenerateAll != nil && *flagGenerateAll) || (flagGenerate != nil && *flagGenerate != "")
}

func checkFlags() error {
	if flagPrintAppVersion != nil && *flagPrintAppVersion {
		version := getVersion(true, true, false)
		fmt.Println(version)
		os.Exit(0)
	}
	if flagGoos == nil || *flagGoos == "" &&
		flagGoarch == nil || *flagGoarch == "" {
		if flagBuildAll == nil || !*flagBuildAll {
			// no building
		}
	}
	return nil
}

func setupLog() error {
	if flagLogLevel != nil && *flagLogLevel != "" {
		switch *flagLogLevel {
		case "error":
			slog.SetLogLoggerLevel(slog.LevelError)
		case "warning":
			slog.SetLogLoggerLevel(slog.LevelWarn)
		case "info":
			slog.SetLogLoggerLevel(slog.LevelInfo)
		case "debug":
			slog.SetLogLoggerLevel(slog.LevelDebug)
		default:
			return errors.New("invalid log level")
		}
		return nil
	}
	slog.SetLogLoggerLevel(slog.LevelError)
	return nil
}

func getRootDir() string {
	cwd, err := os.Getwd()
	if err != nil {
		slog.Error("error getting cwd", "error", err)
		return ""
	}
	for i := 0; i < 3; i++ {
		if cwd == "" || cwd == "." || cwd == "/" {
			slog.Error("error getting root dir", "error", "reached root")
			return ""
		}
		goModPath := filepath.Join(cwd, "go.mod")
		modStat, err := os.Stat(goModPath)
		if err != nil {
			continue
		}
		if modStat.Size() > 0 {
			return cwd
		}
		cwd = filepath.Dir(cwd)
	}
	return ""
}

func generateAll() {
	slog.Debug("generating from all scripts")
	rootPath := getRootDir()
	if rootPath == "" {
		slog.Error("error getting root path")
		return
	}
	command := exec.Command("go", "generate", "./...")
	command.Dir = rootPath
	err := command.Run()
	if err != nil {
		slog.Error("error running go generate ./...", "error", err)
	}
	slog.Info("generated files")
}

func generateSpecific() {
	slog.Debug("generating from specific script")
	rootPath := getRootDir()
	if rootPath == "" {
		slog.Error("error getting root path")
		return
	}
	generateFile := *flagGenerate
	// if !strings.HasPrefix(generateFile, "./") {
	// 	generateFile = "./" + generateFile
	// }
	command := exec.Command("go", "generate", generateFile)
	command.Dir = rootPath
	out, err := command.Output()
	if err != nil {
		slog.Error("error running go generate", "file", generateFile, "error", err, "output", string(out))
		return
	}
	slog.Info("generated files")
}

func getNameFromGoMod() (string, error) {
	slog.Debug("getting name from go.mod")
	if flagAppName != nil && *flagAppName != "" {
		return *flagAppName, nil
	}
	rootPath := getRootDir()
	if rootPath == "" {
		return "", errors.New("error getting root path")
	}
	goModPath := filepath.Join(rootPath, "go.mod")
	goModPathFile, err := os.ReadFile(goModPath)
	if err != nil {
		slog.Error("error getting go.mod file", "error", err)
		return "", nil
	}
	matches := regexGoModName.FindAllSubmatch(goModPathFile, -1)
	if len(matches) < 1 {
		// Not found
		return "", errors.New("module name match not found")
	}
	submatches := matches[len(matches)-1]
	if len(matches) < 1 {
		// Not found
		return "", errors.New("module name match not found")
	}
	fullName := string(submatches[len(submatches)-1])
	fullNameSplit := strings.Split(fullName, "/")
	return fullNameSplit[len(fullNameSplit)-1], nil

	// slog.Debug("matches", matches)
	// for _, v1 := range matches {
	// 	for _, v2 := range v1 {
	// 		slog.Debug("matches", "matches", string(v2))
	// 	}
	// }
	// return "", errors.New("stop")
}

func runBuild() error {
	slog.Debug("running build function")
	name, err := getNameFromGoMod()
	if err != nil {
		// slog.Error("error getting name from go.mod", "error", err)
		return err
	}
	goos := ""
	if flagGoos != nil && *flagGoos != "" {
		goos = *flagGoos
	}
	goarch := ""
	if flagGoarch != nil && *flagGoarch != "" {
		goarch = *flagGoarch
	}
	// buildPath := filepath.Join(getRootDir(), "...")
	buildPath := getRootDir()
	if flagBuildPath != nil && *flagBuildPath != "" {
		buildPath = *flagBuildPath
	}
	output := getRootDir()
	if flagOutput != nil && *flagOutput != "" {
		output = *flagOutput
	}
	if flagBuildOne != nil && *flagBuildOne {
		// Build a single binary
		if flagOutput != nil && *flagOutput != "" {
			output = *flagOutput
		}
		// Build one
		err := buildOne(goos, goarch, name, buildPath, output)
		if err != nil {
			slog.Error("error building", "command", "buildOne", "goos", goos, "goarch", goarch, "error", err)
			return err
		}
		return nil
	}
	if flagBuildAll == nil || !*flagBuildAll {
		// No build flags specified
		return nil
	}

	// Build all binaries

	outStat, err := os.Stat(output)
	if err != nil {
		slog.Error("error getting output dir", "error", err)
	}
	if !outStat.IsDir() {
		slog.Error("error getting output dir", "error", "output is not a directory")
	}
	// Build all
	for _, goos := range goOSList {
		for _, goarch := range goArchList {
			// Build windows for arm64 and amd64
			if goos == "windows" &&
				(goarch != "amd64" && goarch != "arm64") {
				continue
			}
			// Build darwin for arm64 and amd64
			if goos == "darwin" &&
				(goarch != "amd64" && goarch != "arm64") {
				continue
			}
			err := buildOne(goos, goarch, name, buildPath, output)
			if err != nil {
				slog.Error("error building output", "command", "buildOne", "goos", goos, "goarch", goarch, "name", name, "buildPath", buildPath, "output", output)
			}
		}
	}
	return nil
}

func buildOne(goos, goarch, name, buildPath, output string) error {
	slog.Debug("building a single binary", "goos", goos, "goarch", goarch, "name", name, "buildPath", buildPath, "output", output)
	if output == "" {
		output = "."
	}
	outStat, err := os.Stat(output)
	if err != nil {
		return err
	}

	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}

	outName := getBuildName(goos, goarch, name)
	outPath := output

	if !outStat.IsDir() {
		// Get file name
		// outName = filepath.Base(buildPath)
		outName = filepath.Base(output)
		outPath = filepath.Dir(output)
	} else {
		output = filepath.Join(output, outName)
		outPath = output
	}
	useNumCommits := goos == "windows"
	version := getVersion(true, true, useNumCommits)
	ldflags := "-X main.version=" + version + " -X main.appName=" + name + ""

	if goos == "windows" {
		company := defaultCompany
		if flagCompany != nil && *flagCompany != "" {
			company = *flagCompany
		}
		if err := generateWindowsFiles(outName, outPath, version, company); err != nil {
			slog.Error("error generating windows files", "error", err)
			return err
		}
	}

	slog.Debug("running go build", "command", "go build -ldflags \""+ldflags+"\" -o "+output+" "+buildPath)
	cmd := exec.Command("go", "build", "-ldflags", ldflags, "-o", output, buildPath)
	cmdString := "go build " + ldflags + " -o " + output + " " + buildPath
	cmd.Dir = getRootDir()
	usrEnv := os.Environ()
	env := make([]string, 0)
	for _, v := range usrEnv {
		if strings.HasPrefix(v, "GOOS") ||
			strings.HasPrefix(v, "GOARCH") {
			continue
		}
		env = append(env, v)
	}

	env = append(env, "GOOS="+goos)
	env = append(env, "GOARCH="+goarch)
	if flagEnableCGo != nil && *flagEnableCGo {
		env = append(env, "CGO_ENABLED=1")
	} else {
		env = append(env, "CGO_ENABLED=0")
	}

	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		slog.Debug("build log", "goos", goos, "goarch", goarch, "ldflags", ldflags, "output", output, "buildPath", buildPath, "stdout", string(out), "command", cmdString)
	}
	if goos == "windows" {
		// Remove windows files
		if err := os.Remove(filepath.Join(outPath, "resource.syso")); err != nil {
			slog.Error("error removing resource.syso", "error", err, "path", filepath.Join(outPath, "resource.syso"))
			return err
		}
	}
	return err
}

func getBuildName(goos, goarch, name string) string {
	if goos == "windows" {
		return name + "-" + goos + "-" + goarch + ".exe"
	}
	return name + "-" + goos + "-" + goarch
}

func cleanFiles(output string) error {
	slog.Debug("cleaning files", "output", output)
	name, err := getNameFromGoMod()
	if err != nil {
		return err
	}

	if output == "" {
		output = "."
	}
	outStat, err := os.Stat(output)
	if err != nil {
		return err
	}
	if !outStat.IsDir() {
		return errors.New("output should be a directory for clean operation")
	}
	for _, goos := range goOSList {
		for _, goarch := range goArchList {
			if goos == "windows" &&
				(goarch != "amd64" && goarch != "arch64") {
				continue
			}
			buildName := getBuildName(goos, goarch, name)
			filePath := filepath.Join(output, buildName)
			fileStat, err := os.Stat(filePath)
			if err != nil {
				slog.Debug("built binary does not exist", "dir", output, "filename", buildName)
				continue
			}
			if fileStat.IsDir() {
				slog.Debug("built binary path is a directory", "path", filePath)
				continue
			}
			err = os.Remove(filePath)
			if err != nil {
				slog.Error("error removing binary", "error", err)
				return err
			}
		}
	}
	return nil
}

func checkAndClean() {
	if flagClean == nil || !*flagClean {
		// No cleaning specified
		return
	}
	output := ""
	if flagOutput != nil && *flagOutput != "" {
		output = *flagOutput
	}
	err := cleanFiles(output)
	if err != nil {
		slog.Error("error cleaning files", "error", err)
	}
}

// Try to get latest tag, otherwise use "dev"
// version and last commit
func getVersion(includeCommit, skipTaggedCommit, numCommits bool) string {
	version := "v1.0.0"
	commit := "dev"
	joinTagAndCommit := "-"
	if numCommits {
		version = "v1.1.1"
		commit = "1"
		joinTagAndCommit = "."
	}
	rootPath := getRootDir()
	if rootPath == "" {
		// Root path not found
		return version
	}

	if !gitBinaryExists() {
		slog.Error("git binary does not exist")
		if includeCommit {
			return version + joinTagAndCommit + commit
		}
		return version
	}

	lastTag := getLastTagFromGit(rootPath)
	if lastTag != "" {
		version = lastTag
	}

	if includeCommit {
		lastCommit := getLastCommmitFromGit(rootPath, lastTag, skipTaggedCommit, numCommits)
		if lastCommit != "" {
			if numCommits {
				return version + joinTagAndCommit + lastCommit
			}
			return version + joinTagAndCommit + lastCommit[0:8]
		}
	}
	return version
}

func gitBinaryExists() bool {
	cmd := exec.Command("git", "help")
	out, err := cmd.Output()
	if err != nil || out == nil || len(out) < 1 {
		slog.Debug("git binary does not exist")
		return false
	}
	slog.Debug("git binary exists")
	return true
}

// Get last tag from git
// (or v0.0.0 if no tags are present)
func getLastTagFromGit(path string) string {
	slog.Debug("getting last tag from git", "path", path)
	lastTag := "v1.0.0"

	cmd := exec.Command("git", "tag", "--sort=v:refname")
	cmd.Dir = path
	out, err := cmd.Output()
	if err != nil || out == nil || len(out) < 1 {
		slog.Error("error getting git tags", "error", err)
		return "v1.0.0"
	}
	slog.Debug("got git tags")

	outBuf := bytes.NewBuffer(out)

	scanner := bufio.NewScanner(outBuf)
	for scanner.Scan() {
		tag := scanner.Text()
		if tag != "" {
			lastTag = tag
		}
	}

	return lastTag
}

func getLastCommmitFromGit(path, lastTag string, skipTaggedCommit bool, numCommits bool) string {
	slog.Debug("getting last commit from git", "path", path, "lastTag", lastTag, "skipTaggedCommit", skipTaggedCommit, "numCommits", numCommits)
	cmd := exec.Command("git", "log", "--pretty=oneline", "--decorate")
	cmd.Dir = path
	out, err := cmd.Output()
	if err != nil || out == nil || len(out) < 1 {
		slog.Error("error getting git commits", "error", err)
		if numCommits {
			return "1"
		}
		return ""
	}
	slog.Debug("got git commits")

	outBuf := bytes.NewBuffer(out)

	scanner := bufio.NewScanner(outBuf)
	commitNum := 1
	for scanner.Scan() {
		logLine := scanner.Text()
		if logLine == "" {
			continue
		}
		if skipTaggedCommit &&
			lastTag != "" &&
			strings.Contains(logLine, "tag: "+lastTag) {
			// Last commit is tagged, return empty
			slog.Debug("last commit is tagged, returning empty", "lastTag", lastTag, "line", logLine)
			if numCommits {
				return "1"
			}
			return ""
		}
		if numCommits {
			commitNum++
			continue
		}
		slog.Debug("last commit is not tagged, returning empty", "lastTag", lastTag, "line", logLine)
		commitSplit := strings.Split(logLine, " ")
		return commitSplit[0]
	}
	if numCommits {
		return strconv.Itoa(commitNum)
	}

	return lastTag
}

func installGoVersionInfo() error {
	cmd := exec.Command("go", "install", "github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest")

	return cmd.Run()
}

func getGoPath() string {
	cmd := exec.Command("go", "env", "GOPATH")
	cmdOutGP, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.Trim(string(cmdOutGP), " \n")
}

func runGoVersionInfo(filePathManifest string) error {
	slog.Debug("running goversioninfo", "path", filePathManifest)
	err := installGoVersionInfo()
	if err != nil {
		return err
	}
	goPath := getGoPath()
	if goPath == "" {
		return errors.New("gopath is empty")
	}
	infopath := filepath.Join(goPath, "bin", "goversioninfo")
	cmd := exec.Command(infopath, "-icon=icon.ico", "-manifest="+filePathManifest)
	out, err := cmd.Output()
	if err != nil {
		slog.Error("command output", "output", string(out))
	}
	// log.Printf("%s", string(out))
	return err
}

func generateWindowsFiles(name, output, version, company string) error {
	slog.Debug("generating windows files", "name", name, "output", output, "version", version, "company", company)
	rootPath := getRootDir()
	if rootPath == "" {
		return errors.New("root path not found")
	}
	if output == "" {
		output = rootPath
	}
	if version == "" {
		version = getVersion(true, true, true)
	}
	outStat, err := os.Stat(output)
	if err != nil || !outStat.IsDir() {
		output = filepath.Dir(output)
		outStat, err = os.Stat(output)
		if err != nil {
			return err
		}
		if !outStat.IsDir() {
			return errors.New("output path not found")
		}
	}
	filePathVersionInfo := filepath.Join(output, "versioninfo.json")
	filePathManifest := filepath.Join(output, name+".manifest")
	if err = generateVersionInfo(version, filePathVersionInfo, company, name); err != nil {
		return err
	}
	if err = generateManifest(name, version, filePathManifest); err != nil {
		return err
	}

	iconPath := filepath.Join(output, "icon.ico")
	if _, err := os.Stat(filepath.Join(output, "icon.ico")); err != nil {
		// repository root dir does not contain icon.ico file
		iconPath = filepath.Join(rootPath, "icon.ico")
		if _, err := os.Stat(iconPath); err != nil {
			iconPath = filepath.Join(rootPath, "assets", "icon.ico")
			if _, err := os.Stat(iconPath); err != nil {
				iconPath = filepath.Join(rootPath, "scripts", "gen", "icon.ico")
			}
		}

		if flagWindowsIconPath != nil && *flagWindowsIconPath != "" {
			iconPath = *flagWindowsIconPath
		}

		slog.Debug("Reading icon.ico data", "filepath", iconPath)
		iconData, err := os.ReadFile(iconPath)
		if err != nil {
			return err
		}
		// Write data to dst
		slog.Debug("Writing icon.ico data to output dir", "filepath", filepath.Join(output, "icon.ico"))
		err = os.WriteFile(filepath.Join(output, "icon.ico"), iconData, 0644)
		if err != nil {
			return err
		}
	}

	err = runGoVersionInfo(filePathManifest)
	if err != nil {
		slog.Error("error running goversioninfo", "error", err)
		return err
	}
	slog.Debug("removing generated windows files", "manifest", filePathManifest, "versioninfo", filePathVersionInfo)
	if err := os.Remove(filePathVersionInfo); err != nil {
		slog.Error("error removing version info")
		return err
	}
	if err := os.Remove(filepath.Join(output, "icon.ico")); err != nil {
		slog.Error("error removing icon")
		return err
	}
	if err := os.Remove(filePathManifest); err != nil {
		slog.Error("error removing manifest")
		return err
	}

	// if err := os.Remove(filepath.Join(output, "resource.syso")); err != nil {
	// 	slog.Error("error removing resource.syso")
	// 	return err
	// }

	return nil
}

func generateVersionInfo(v string, filePath string, company, packageName string) error {
	slog.Debug("generating windows version info", "packageName", packageName, "output", filePath, "version", v, "company", company)
	if v == "" {
		v = "1.1.1.1"
	}

	f, err := os.Create(filePath)
	if err != nil {
		slog.Error("error creating versioninfo.json file", "error", err)
		return err
	}
	defer f.Close()
	v = strings.TrimPrefix(v, "v")
	vsplit := strings.Split(v, ".")
	if len(vsplit) < 4 {
		vsplit = []string{"1", "1", "1", "1"}
	}
	data := struct {
		CompanyName    string
		InternalName   string
		LegalCopyright string
		PackageName    string
		Version        string
		Major          string
		Minor          string
		Patch          string
		Build          string
	}{
		CompanyName:    company,
		InternalName:   packageName + ".exe",
		LegalCopyright: "Copyright 2026 @ " + company,
		PackageName:    packageName,
		Version:        v,
		Major:          vsplit[0],
		Minor:          vsplit[1],
		Patch:          vsplit[2],
		Build:          vsplit[3],
	}

	return tmplVersionInfo.Execute(f, data)
}

func generateManifest(packageName, v, filePath string) error {
	slog.Debug("generating windows manifest", "packageName", packageName, "output", filePath, "version", v)
	v = strings.TrimPrefix(v, "v")
	vsplit := strings.Split(v, ".")
	if len(vsplit) < 4 {
		vsplit = []string{"1", "1", "1", "1"}
	}
	var maj, min, patch, build int
	maj, _ = strconv.Atoi(vsplit[0])
	min, _ = strconv.Atoi(vsplit[1])
	patch, _ = strconv.Atoi(vsplit[2])
	build, _ = strconv.Atoi(vsplit[3])

	f, err := os.Create(filePath)
	if err != nil {
		slog.Error("error creating manifest file", "error", err)
		return err
	}
	defer f.Close()
	data := struct {
		// CompanyName    string
		// InternalName   string
		// LegalCopyright string
		CompanyPackageName string
		Version            string
		Major              int
		Minor              int
		Patch              int
		Build              int
	}{
		// CompanyName:    company,
		// InternalName:   packageName + ".exe",
		// LegalCopyright: "Copyright 2026 @ " + company,
		CompanyPackageName: packageName,
		Version:            v,
		Major:              maj,
		Minor:              min,
		Patch:              patch,
		Build:              build,
	}
	return tmplManifest.Execute(f, data)
}

var tmplVersionInfo = template.Must(template.New("").Parse(`{{"{"}}
	"FixedFileInfo": {{"{"}}
		"FileVersion": {{"{"}}
			"Major": {{ .Major }},
			"Minor": {{ .Minor }},
			"Patch": {{ .Patch }},
			"Build": {{ .Build }}
		{{"}"}},
		"ProductVersion": {{"{"}}
			"Major": {{ .Major }},
			"Minor": {{ .Minor }},
			"Patch": {{ .Patch }},
			"Build": {{ .Build }}
		{{"}"}},
		"FileFlagsMask": "3f",
		"FileFlags ": "00",
		"FileOS": "040004",
		"FileType": "01",
		"FileSubType": "00"
	{{"}"}},
	"StringFileInfo": {{"{"}}
		"Comments": "",
		"CompanyName": "{{ .CompanyName }}",
		"FileDescription": "",
		"FileVersion": "v{{ .Major }}.{{ .Minor }}.{{ .Patch }}",
		"InternalName": "{{ .InternalName }}",
		"LegalCopyright": "{{ .LegalCopyright }}",
		"LegalTrademarks": "",
		"OriginalFilename": "{{ .InternalName }}",
		"PrivateBuild": "",
		"ProductName": "{{ .PackageName }}",
		"ProductVersion": "v{{ .Major }}.{{ .Minor }}.{{ .Patch }}.{{ .Build }}",
		"SpecialBuild": ""
	{{"}"}},
	"VarFileInfo": {{"{"}}
		"Translation": {{"{"}}
			"LangID": "0409",
			"CharsetID": "04B0"
		{{"}"}}
	{{"}"}},
	"IconPath": "",
	"ManifestPath": ""
{{"}"}}`))

var tmplManifest = template.Must(template.New("").Parse(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity
    type="win32"
    name="{{ .CompanyPackageName }}"
    version="{{ .Major }}.{{ .Minor }}.{{ .Patch }}.{{ .Build }}"
    processorArchitecture="*"/>
 <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
   <security>
     <requestedPrivileges>
       <requestedExecutionLevel
         level="asInvoker"
         uiAccess="false"/>
       </requestedPrivileges>
   </security>
 </trustInfo>
</assembly>`))
