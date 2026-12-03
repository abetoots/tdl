package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChatExportAfterFlags(t *testing.T) {
	c := NewChatExport()
	require.NoError(t, c.ParseFlags([]string{"--after", "one,two.json", "--after", "three.json", "-f", "ID > 0"}))
	after, err := c.Flags().GetStringArray("after")
	require.NoError(t, err)
	require.Equal(t, []string{"one,two.json", "three.json"}, after)
	require.Empty(t, c.Flags().Lookup("after").Shorthand)
	filter, err := c.Flags().GetString("filter")
	require.NoError(t, err)
	require.Equal(t, "ID > 0", filter)
	require.Equal(t, "tdl-export.json", c.Flags().Lookup("output").DefValue)
}
