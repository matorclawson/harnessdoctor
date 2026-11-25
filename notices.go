package main

import _ "embed"

//go:embed LICENSE
var projectLicense string

//go:embed licenses/go.txt
var goLicense string

//go:embed licenses/go-bundled-dependencies.txt
var goDependencies string

//go:embed licenses/dostoevsky.txt
var engineLicense string

var binaryNotices = projectLicense + "\nDostoevsky\n" + engineLicense + "\nGo runtime\n" + goLicense + "\nGo dependencies\n" + goDependencies
