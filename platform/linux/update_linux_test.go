package main

import (
	"testing"

	"octact/core/testdata/updatetest"
)

func TestUpdateLockAndSharedImage(t *testing.T) { updatetest.FileOperations(t, platform{}) }
func TestNativeUpdateTransaction(t *testing.T)  { updatetest.Transaction(t, platform{}) }
