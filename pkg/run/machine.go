package run

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrInvalidTransition    = errors.New("run: invalid state transition")
	ErrTransitionInProgress = errors.New("run: transition already in progress")
)

type State string
type Event string

const (
	StateAdding         State = "Adding"
	StateProvisioning   State = "Provisioning"
	StateIdle           State = "Idle"
	StateStopped        State = "Stopped"
	StateStarting       State = "Starting"
	StateRunningPrimary State = "RunningPrimary"
	StateExited         State = "Exited"
	StateFailing        State = "Failing"
	StateFailingOver    State = "FailingOver"
	StateRunningBackup  State = "RunningBackup"
	StateRestoring      State = "Restoring"
	StateStopping       State = "Stopping"
	StateTerminating    State = "Terminating"
	StateTerminated     State = "Terminated"
	StatePurging        State = "Purging"
	StatePurged         State = "Purged"
	StateMoving         State = "Moving"
	StateUpdating       State = "Updating"
	StateRollingBack    State = "RollingBack"
	StateFailed         State = "Failed"
)

// IsStopped includes older stacks and stacks provisioned for a later start.
func IsStopped(state State) bool { return state == StateStopped || state == StateIdle }

// Transitional states hold LockedBy; all other commands rejected while locked.
var transitionalStates = map[State]bool{
	StateAdding:       true,
	StateProvisioning: true,
	StateStarting:     true,
	StateFailingOver:  true,
	StateRestoring:    true,
	StateStopping:     true,
	StateTerminating:  true,
	StatePurging:      true,
	StateMoving:       true,
	StateUpdating:     true,
	StateRollingBack:  true,
}

const (
	EventCreateStack           Event = "CreateStack"
	EventAddStack              Event = "AddStack"
	EventAddDone               Event = "AddDone"
	EventBackupRestoreStart    Event = "BackupRestoreStart"
	EventBackupRestorePrepared Event = "BackupRestorePrepared"
	EventProvisionDone         Event = "ProvisionDone"
	EventProvisionAndStart     Event = "ProvisionAndStart"
	EventStartStack            Event = "StartStack"
	EventStartDone             Event = "StartDone"
	EventStartFailed           Event = "StartFailed"
	EventContainerExited       Event = "ContainerExited"
	EventHealthFailed          Event = "HealthFailed"
	EventPrimaryHealthy        Event = "PrimaryHealthy"
	EventBackupHealthy         Event = "BackupHealthy"
	EventFailStack             Event = "FailStack"
	EventFailoverStart         Event = "FailoverStart"
	EventFailoverDone          Event = "FailoverDone"
	EventFailoverFailed        Event = "FailoverFailed"
	EventRestoreStart          Event = "RestoreStart"
	EventRestoreDone           Event = "RestoreDone"
	EventRestoreFailed         Event = "RestoreFailed"
	EventStopStack             Event = "StopStack"
	EventStopDone              Event = "StopDone"
	EventStopFailed            Event = "StopFailed"
	EventTerminateStack        Event = "TerminateStack"
	EventTerminateDone         Event = "TerminateDone"
	EventReprovisionStack      Event = "ReprovisionStack"
	EventMoveStarted           Event = "MoveStarted"
	EventMoveCompleted         Event = "MoveCompleted"
	EventUpdateStack           Event = "UpdateStack"
	EventUpdateDone            Event = "UpdateDone"
	EventUpdateFailed          Event = "UpdateFailed"
	EventRollbackDone          Event = "RollbackDone"
	EventRollbackFailed        Event = "RollbackFailed"
	EventPurgeStack            Event = "PurgeStack"
	EventPurgeDone             Event = "PurgeDone"
)

type Transition struct {
	From  State
	Event Event
	To    State
}

var transitions = []Transition{
	{StateIdle, EventBackupRestoreStart, StateRestoring},
	{StateRestoring, EventBackupRestorePrepared, StateProvisioning},
	{StateIdle, EventCreateStack, StateProvisioning},
	{StateIdle, EventAddStack, StateAdding},
	{StateFailed, EventAddStack, StateAdding},
	{StateAdding, EventAddDone, StateProvisioning},
	{StateAdding, EventFailStack, StateFailed},
	{StateProvisioning, EventProvisionDone, StateIdle},
	{StateProvisioning, EventProvisionAndStart, StateStarting},
	{StateProvisioning, EventFailStack, StateFailed},
	{StateIdle, EventStartStack, StateStarting},
	{StateStopped, EventStartStack, StateStarting},
	{StateExited, EventStartStack, StateStarting},
	{StateFailed, EventStartStack, StateStarting},
	{StateStarting, EventStartDone, StateRunningPrimary},
	{StateStarting, EventStartFailed, StateFailed},
	{StateStarting, EventContainerExited, StateExited},
	{StateStarting, EventHealthFailed, StateFailing},
	{StateRunningPrimary, EventFailStack, StateFailed},
	{StateRunningPrimary, EventContainerExited, StateExited},
	{StateRunningBackup, EventContainerExited, StateExited},
	{StateFailing, EventContainerExited, StateExited},
	{StateRunningPrimary, EventHealthFailed, StateFailing},
	{StateRunningBackup, EventHealthFailed, StateFailing},
	{StateFailing, EventPrimaryHealthy, StateRunningPrimary},
	{StateFailing, EventBackupHealthy, StateRunningBackup},
	{StateExited, EventPrimaryHealthy, StateRunningPrimary},
	{StateExited, EventBackupHealthy, StateRunningBackup},
	{StateRunningPrimary, EventFailoverStart, StateFailingOver},
	{StateFailingOver, EventFailoverDone, StateRunningBackup},
	{StateFailingOver, EventFailoverFailed, StateFailed},
	{StateRunningBackup, EventRestoreStart, StateRestoring},
	{StateRestoring, EventRestoreDone, StateRunningPrimary},
	{StateRestoring, EventRestoreFailed, StateFailed},
	{StateRunningPrimary, EventStopStack, StateStopping},
	{StateRunningBackup, EventStopStack, StateStopping},
	{StateFailed, EventStopStack, StateStopping},
	{StateFailing, EventStopStack, StateStopping},
	{StateExited, EventStopStack, StateStopping},
	{StateIdle, EventStopStack, StateStopped},
	{StateStopped, EventStopStack, StateStopped},
	{StateStopping, EventStopDone, StateStopped},
	{StateStopping, EventStopFailed, StateFailed},
	{StateStopped, EventTerminateStack, StateTerminating},
	{StateTerminating, EventTerminateDone, StateTerminated},
	{StateTerminated, EventReprovisionStack, StateProvisioning},
	{StateTerminated, EventPurgeStack, StatePurging},
	{StatePurging, EventPurgeDone, StatePurged},
	{StateRunningPrimary, EventUpdateStack, StateUpdating},
	{StateUpdating, EventUpdateDone, StateRunningPrimary},
	{StateUpdating, EventUpdateFailed, StateRollingBack},
	{StateUpdating, EventFailStack, StateFailed},
	{StateRollingBack, EventRollbackDone, StateRunningPrimary},
	{StateRollingBack, EventRollbackFailed, StateFailed},
}

// transitionMap is indexed as from→event→to for O(1) lookup.
var transitionMap map[State]map[Event]State

func init() {
	transitionMap = make(map[State]map[Event]State)
	for _, t := range transitions {
		if transitionMap[t.From] == nil {
			transitionMap[t.From] = make(map[Event]State)
		}
		transitionMap[t.From][t.Event] = t.To
	}
}

type StackInstance struct {
	ID            string
	NodeID        string // execution host retained across failure and stop retries
	State         State
	PreviousState State
	LockedBy      string
	UpdatedAt     time.Time
}

type StateMachine interface {
	Apply(ctx context.Context, instance *StackInstance, event Event) (*StackInstance, error)
	ValidTransitions(state State) []Event
}

type machine struct{}

func New() StateMachine { return &machine{} }

func (m *machine) Apply(ctx context.Context, inst *StackInstance, ev Event) (*StackInstance, error) {
	if transitionalStates[inst.State] && inst.LockedBy != "" {
		// Only the completion/failure event for this transition may proceed.
		toMap := transitionMap[inst.State]
		if _, ok := toMap[ev]; !ok {
			return nil, ErrTransitionInProgress
		}
	}

	toMap, ok := transitionMap[inst.State]
	if !ok {
		return nil, fmt.Errorf("%w: no transitions from %s", ErrInvalidTransition, inst.State)
	}
	next, ok := toMap[ev]
	if !ok {
		return nil, fmt.Errorf("%w: %s -[%s]-> ?", ErrInvalidTransition, inst.State, ev)
	}

	updated := *inst
	updated.PreviousState = inst.State
	updated.State = next
	updated.UpdatedAt = time.Now().UTC()

	if transitionalStates[next] {
		updated.LockedBy = "control"
	} else {
		updated.LockedBy = ""
	}

	return &updated, nil
}

func (m *machine) ValidTransitions(state State) []Event {
	toMap := transitionMap[state]
	result := make([]Event, 0, len(toMap))
	for ev := range toMap {
		result = append(result, ev)
	}
	return result
}
