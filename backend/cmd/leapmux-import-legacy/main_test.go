package main

import (
	"os"
	"testing"

	"github.com/leapmux/leapmux/util/accountpaths/accountpathstest"
)

func TestMain(m *testing.M) {
	os.Exit(accountpathstest.Run(m))
}
