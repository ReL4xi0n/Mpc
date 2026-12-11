package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSingleInstance(t *testing.T) {
	release, ok, err := acquireSingleInstance(`Local\MpcTest`)
	require.NoError(t, err)
	require.True(t, ok)

	_, ok2, err := acquireSingleInstance(`Local\MpcTest`)
	require.NoError(t, err)
	require.False(t, ok2, "second acquire must report another instance")

	release()

	release3, ok3, err := acquireSingleInstance(`Local\MpcTest`)
	require.NoError(t, err)
	require.True(t, ok3, "after release the name is free again")
	release3()
}
