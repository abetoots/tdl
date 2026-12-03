package cmd

import (
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/app/chat"
)

func TestChatExportAfterFlags(t *testing.T) {
	var opts chat.ExportOptions
	flags := pflag.NewFlagSet("export", pflag.ContinueOnError)
	registerChatExportFlags(flags, &opts)
	require.NoError(t, flags.Parse([]string{"--after", "one,two.json", "--after", "three.json", "-f", "ID > 0"}))
	require.Equal(t, []string{"one,two.json", "three.json"}, opts.After)
	require.Empty(t, flags.Lookup("after").Shorthand)
	require.Equal(t, "ID > 0", opts.Filter)
	require.Equal(t, "tdl-export.json", flags.Lookup("output").DefValue)
	require.NotNil(t, NewChatExport().Flags().Lookup("after"))
}
