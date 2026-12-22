package cmd

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/cli-runtime/pkg/genericclioptions"

	"github.com/gdamore/tcell/v2"
	"github.com/kubecost/kubectl-cost/pkg/cmd/display"
	"github.com/kubecost/kubectl-cost/pkg/cmd/utilities"
	"github.com/kubecost/kubectl-cost/pkg/query"
	"github.com/rivo/tview"
	"github.com/spf13/cobra"
)

type CostOptionsTUI struct {
	query.QueryBackendOptions
	displayOptions display.AllocationDisplayOptions
}

func newCmdTUI(streams genericclioptions.IOStreams) *cobra.Command {
	kubeO := utilities.NewKubeOptions(streams)
	tuiO := &CostOptionsTUI{}

	cmd := &cobra.Command{
		Use:   "tui",
		Short: "interface with the kubecost API with a TUI",
		RunE: func(c *cobra.Command, args []string) error {
			if err := kubeO.Complete(c, args); err != nil {
				return err
			}
			if err := kubeO.Validate(); err != nil {
				return err
			}

			if err := tuiO.QueryBackendOptions.Complete(kubeO.RestConfig); err != nil {
				return fmt.Errorf("completing query options: %s", err)
			}
			if err := tuiO.QueryBackendOptions.Validate(); err != nil {
				return fmt.Errorf("validating query options: %s", err)
			}

			return runTUI(kubeO, tuiO.displayOptions, tuiO.QueryBackendOptions)
		},
	}

	utilities.AddKubeOptionsFlags(cmd, kubeO)
	query.AddQueryBackendOptionsFlags(cmd, &tuiO.QueryBackendOptions)

	return cmd
}

// aggregationTableOptions is designed in order to encapsulate
// the information necessary to display aggregation options
// and update the aggregation from the TUI.
type aggregationTableOptions struct {
	aggregation    string
	headers        []string
	titleExtractor func(string) ([]string, error)
}

func deploymentTitleExtractor(aggregationName string) ([]string, error) {
	sp := strings.Split(aggregationName, "/")

	if len(sp) != 2 {
		return nil, fmt.Errorf("deployment title should have 2 fields")
	}

	return sp, nil
}

// see the results of /model/aggregatedCostModel?window=1d&aggregation=controller

func controllerTitleExtractor(aggregationName string) ([]string, error) {
	sp := strings.Split(aggregationName, "/")

	if len(sp) != 2 {
		return nil, fmt.Errorf("controller title should have 2 fields")
	}

	return sp, nil
}

func podTitleExtractor(aggregationName string) ([]string, error) {
	sp := strings.Split(aggregationName, "/")

	if len(sp) != 2 {
		return nil, fmt.Errorf("pod title should have 2 fields")
	}

	return sp, nil
}

func noopTitleExtractor(aggregationName string) ([]string, error) {
	return []string{aggregationName}, nil
}

// this is the set of options that the TUI builds the aggregation
// selection from
var aggregationOptions = map[string]aggregationTableOptions{
	"namespace": {
		headers:        []string{"Namespace"},
		titleExtractor: noopTitleExtractor,
	},
	"deployment": {
		headers:        []string{"Namespace", "Deployment"},
		titleExtractor: deploymentTitleExtractor,
	},
	"controller": {
		headers:        []string{"Namespace", "Controller"},
		titleExtractor: controllerTitleExtractor,
	},
	"pod": {
		headers:        []string{"Namespace", "Pod"},
		titleExtractor: podTitleExtractor,
	},
}

// this is the set of options that the TUI builds the window
// selection from
var windowOptions = []string{
	"1d",
	"2d",
	"3d",
	"7d",
	"14d",
	"30d",
}

func populateDisplayOptionsList(displayOptionsList *tview.List, do *display.AllocationDisplayOptions, redrawTable func(), navigateTable func()) {
	showCPU := func() {
		do.ShowCPUCost = !do.ShowCPUCost
		redrawTable()
	}

	showMemory := func() {
		do.ShowMemoryCost = !do.ShowMemoryCost
		redrawTable()
	}

	showPV := func() {
		do.ShowPVCost = !do.ShowPVCost
		redrawTable()
	}

	showGPU := func() {
		do.ShowGPUCost = !do.ShowGPUCost
		redrawTable()
	}

	showNetwork := func() {
		do.ShowNetworkCost = !do.ShowNetworkCost
		redrawTable()
	}

	showShared := func() {
		do.ShowSharedCost = !do.ShowSharedCost
		redrawTable()
	}

	displayOptionsList.ShowSecondaryText(false).
		AddItem("Show CPU", "", 'c', showCPU).
		AddItem("Show Memory", "", 'm', showMemory).
		AddItem("Show PV", "", 'p', showPV).
		AddItem("Show GPU", "", 'g', showGPU).
		AddItem("Show Network", "", 'n', showNetwork).
		AddItem("Show Shared", "", 's', showShared).
		AddItem("Navigate Table", "", 't', navigateTable).
		AddItem("ESC to change other options", "", '-', nil)
}

func buildAggregateByDropdown(aggregation *[]string, requeryData func()) *tview.DropDown {
	aggregationDropdown := tview.NewDropDown().SetLabel("Aggregate by: ")
	aggregationStrings := slices.Sorted(maps.Keys(aggregationOptions))

	aggregationEvent := func(selection string, index int) {
		if selection == "namespace" {
			*aggregation = []string{"cluster", "namespace"}
		} else {
			*aggregation = []string{"cluster", "namespace", selection}
		}
		requeryData()
	}

	aggregationDropdown.SetOptions(aggregationStrings, aggregationEvent)

	return aggregationDropdown
}

func buildWindowDropdown(windowIndex *int, requeryData func()) *tview.DropDown {
	windowDropdown := tview.NewDropDown().SetLabel("Query window: ")
	windowEvent := func(selection string, index int) {
		*windowIndex = index
		requeryData()
	}
	windowDropdown.SetOptions(windowOptions, windowEvent)

	return windowDropdown
}

// queryResult is the outcome of one background allocation query, along with
// the selections it was made with.
type queryResult struct {
	aggregation []string
	window      string
	allocations []map[string]query.Allocation
	err         error
}

// tuiView is the state shown in the table. It belongs to the UI goroutine:
// after app.Run starts, only touch it from inside tview callbacks.
type tuiView struct {
	table          *tview.Table
	displayOptions display.AllocationDisplayOptions
	currencyCode   string

	// The data on screen and the selections it was queried with, which can
	// differ from the dropdowns while a query is in progress.
	aggregation []string
	window      string
	allocations map[string]query.Allocation
	lastUpdated time.Time

	// noData is shown in place of the table when a query returned nothing.
	noData string
}

// apply takes in the result of a query and redraws.
func (v *tuiView) apply(r queryResult) {
	switch {
	case errors.Is(r.err, query.ErrNoData) || (r.err == nil && len(r.allocations) == 0):
		v.noData = noDataMessage(r.window, "")
		v.allocations = nil
	case r.err != nil:
		// Keep the previous table and report the failure in its title rather
		// than logging over the screen.
		v.table.SetTitle(tview.Escape(fmt.Sprintf(" Query failed: %s ", r.err)))
		v.table.SetBorder(true)
		return
	default:
		v.noData = ""
		v.aggregation = r.aggregation
		v.window = r.window
		v.allocations = r.allocations[0]
		v.lastUpdated = time.Now()
	}
	v.redraw()
}

func (v *tuiView) redraw() {
	v.table.Clear()
	v.table.SetBorder(true)

	if v.noData != "" {
		v.table.SetTitle(tview.Escape(fmt.Sprintf(" %s ", v.noData)))
		return
	}

	// Nothing has been queried successfully yet.
	if v.aggregation == nil {
		return
	}

	// This is the magic. Because go-pretty supports rendering a table as CSV,
	// we can re-use all the hard work from building the normal terminal output
	// table here. This TUI library needs us to build tables from a 2D array.
	// The CSV-rendered (string) go-pretty table, nicely sorted and everything,
	// is parsed into a 2D array and then the TUI table is built from that.
	tWriter := display.MakeAllocationTable(v.aggregation, v.allocations, v.displayOptions, v.currencyCode, true)

	if err := setTableFromCSV(v.table, tWriter.RenderCSV()); err != nil {
		v.table.SetTitle(tview.Escape(fmt.Sprintf(" failed to set table from CSV: %s ", err)))
		return
	}

	v.table.SetTitle(fmt.Sprintf(" %s Monthly Rate - Window %s - Updated %02d:%02d:%02d ", v.aggregation, v.window, v.lastUpdated.Hour(), v.lastUpdated.Minute(), v.lastUpdated.Second()))
}

func runTUI(ko *utilities.KubeOptions, do display.AllocationDisplayOptions, qo query.QueryBackendOptions) error {
	app := tview.NewApplication()

	table := tview.NewTable()

	var windowIndex int = 0
	aggregation := []string{"cluster", "namespace"}

	// TODO: use flags for service name
	currencyCode, err := query.QueryCurrencyCode(query.CurrencyCodeParameters{
		Ctx:                 context.Background(),
		QueryBackendOptions: qo,
	})
	if err != nil {
		slog.Debug("failed to get currency code, displaying as empty string", "error", err)
		currencyCode = ""
	}

	view := &tuiView{table: table, displayOptions: do, currencyCode: currencyCode}

	// cancelQuery cancels the most recently started query.
	var cancelMutex sync.Mutex
	cancelQuery := context.CancelFunc(func() {})

	requeryData := func() {
		// Read the selections here, on the calling goroutine.
		result := queryResult{aggregation: aggregation, window: windowOptions[windowIndex]}

		// Cancel any previously started query. This prevents selecting a huge
		// window from blocking the user from selecting a different window
		// before the query finishes.
		ctx, cancel := context.WithCancel(context.Background())
		cancelMutex.Lock()
		cancelQuery()
		cancelQuery = cancel
		cancelMutex.Unlock()

		// This makes requerying data async, so as to not lock up the UI on
		// large window queries. If a user selects a large window on a large
		// cluster without this, they will think the UI has crashed when it
		// is merely dealing with blocking IO, waiting on the kubecost API
		// and prometheus to aggregate a huge amount of data.
		//
		// TODO: Display an indication to the user that a query is in progress
		go func() {
			// TODO: use flags for service name
			result.allocations, result.err = query.QueryAllocation(query.AllocationParameters{
				Ctx: ctx,
				QueryParams: map[string]string{
					"window":      result.window,
					"aggregate":   strings.Join(result.aggregation, ","),
					"accumulate":  "true",
					"includeIdle": "true",
				},
				QueryBackendOptions: qo,
			})

			// Blocks until app.Run is processing events.
			app.QueueUpdateDraw(func() {
				// Canceled in favor of a more recent request from the user.
				if ctx.Err() == nil {
					view.apply(result)
				}
			})
		}()
	}

	displayOptionsList := tview.NewList()

	// SetDoneFunc sets what happens when the user hits ESC
	// or TAB (if not focused on the list). When finished
	// navigating, we go back to the main options list.
	navigate := func() {
		app.SetFocus(table)
		table.SetDoneFunc(func(key tcell.Key) {
			app.SetFocus(displayOptionsList)
		})
	}
	populateDisplayOptionsList(displayOptionsList, &view.displayOptions, view.redraw, navigate)

	aggregationDropdown := buildAggregateByDropdown(&aggregation, requeryData)
	windowDropdown := buildWindowDropdown(&windowIndex, requeryData)

	// The other DoneFuncs cycle between the options selections,
	// which are the display list and the dropdowns.
	displayOptionsList.SetDoneFunc(func() {
		app.SetFocus(aggregationDropdown)
	})

	aggregationDropdown.SetDoneFunc(func(key tcell.Key) {
		app.SetFocus(windowDropdown)
	})

	windowDropdown.SetDoneFunc(func(key tcell.Key) {
		app.SetFocus(displayOptionsList)
	})

	optionsFlex := tview.NewFlex()
	optionsFlex.AddItem(displayOptionsList, 0, 1, true)

	dropDownFlex := tview.NewFlex()
	dropDownFlex.SetDirection(tview.FlexRow)
	dropDownFlex.AddItem(aggregationDropdown, 0, 1, true)
	dropDownFlex.AddItem(windowDropdown, 0, 1, true)

	optionsFlex.AddItem(dropDownFlex, 0, 1, true)

	fb := tview.NewFlex().AddItem(table, 0, 1, false).AddItem(optionsFlex, 8, 1, true)
	fb.SetDirection(tview.FlexRow)

	requeryData()

	if err := app.SetRoot(fb, true).Run(); err != nil {
		return fmt.Errorf("failed to run TUI: %s", err)
	}

	return nil
}

func setTableFromCSV(table *tview.Table, csvString string) error {
	// make into a Reader so we can use Golang's CSV parsing
	reader := csv.NewReader(strings.NewReader(csvString))
	parsed, err := reader.ReadAll()
	if err != nil {
		return fmt.Errorf("failed to read CSV string: %s", err)
	}

	headerColor := tcell.ColorYellow

	for rowNum, rowValue := range parsed {
		for colNum, colValue := range rowValue {
			cell := tview.NewTableCell(colValue)

			// Make the header (first row) stand out
			if rowNum == 0 {
				cell = cell.SetTextColor(headerColor)
			}

			table.SetCell(rowNum, colNum, cell)
		}
	}

	return nil
}
