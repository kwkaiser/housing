package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

func newCostsCmd(dataDir *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "costs",
		Short: "Manage the record of what housing has spent",
		Args:  cobra.NoArgs,
	}
	var since string
	sync := &cobra.Command{
		Use:   "sync",
		Short: "Record Apify charges from Apify's run history",
		Long: "List Apify actor runs and record what each one charged, attributing a run to the job that was\n" +
			"running when it started. Runs already recorded are corrected to Apify's latest figure, so this is\n" +
			"safe to repeat; use it to backfill charges from before costs were tracked.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var from time.Time
			if since != "" {
				var err error
				if from, err = time.ParseInLocation(store.DayLayout, since, time.Local); err != nil {
					return fmt.Errorf("--since: %w", err)
				}
			}
			svc, err := openService(cmd, *dataDir)
			if err != nil {
				return err
			}
			defer svc.Close()
			res, err := svc.SyncApifyCharges(cmd.Context(), from, nil)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "apify: %d charged runs, %d added ($%.4f), %d updated, %d outside any job\n",
				res.Runs, res.Added, res.AddedUSD, res.Updated, res.Unmatched)
			return nil
		},
	}
	sync.Flags().StringVar(&since, "since", "", "only runs started on or after this day (YYYY-MM-DD); default all")
	cmd.AddCommand(sync)
	return cmd
}
