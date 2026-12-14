package coordination

import (
	"encoding/json"
	"time"

	bolt "go.etcd.io/bbolt"
)

// NativeSteeringBinding names an enrolled native conversation, not a repository.
// Only the trusted native task path accepts it. Ordinary members, file claims,
// work placement and checkpoint migration retain verified repository checks.
func NativeSteeringBinding(node, owner, runtime, session, directory string) (*Binding, error) {
	if !validHex(node, 16) || !validText(owner, 256) || !validText(session, 192) || !validText(directory, 4096) {
		return nil, ErrInvalid
	}
	switch runtime {
	case "codex", "claude", "pi", "opencode":
	default:
		return nil, ErrInvalid
	}
	id := digest([]byte("webmux-native-steering/v1\n" + node + "\n" + owner + "\n" + runtime + "\n" + session))
	return &Binding{ID: id, Repository: "native-session:" + id, Worktree: directory, Source: "native-session"}, nil
}

func nativeSteeringProject(input NativeTaskInput) bool {
	if input.Project == nil {
		return false
	}
	if input.Project.Source == "verified-git" {
		return validBinding(input.Project)
	}
	if input.ExecutionHost != input.Ref.Node {
		return false
	}
	expected, err := NativeSteeringBinding(input.Ref.Node, input.Ref.Owner, input.Runtime, input.NativeSession, input.Project.Worktree)
	return err == nil && *input.Project == *expected
}

// Managed sources retain the project they were admitted to. Changing the
// checkout's Git identity cannot move a retained native thread to a new scope.
func managedSteeringProject(tx *bolt.Tx, owner, runtime, session, directory string, project *Binding) (bool, error) {
	if runtime != "codex" {
		return false, nil
	}
	b, err := managedExecutions(tx, false)
	if err != nil || b == nil {
		return false, err
	}
	claim, exists, err := get[ManagedExecution](b, managedKey(owner, session))
	if err != nil || !exists {
		return false, err
	}
	if !claim.valid() || claim.Owner != owner || claim.Thread != session {
		return false, ErrManagedExecutionConflict
	}
	if claim.Project == "" {
		return false, nil
	}
	if project == nil || project.Source != "verified-git" || !validBinding(project) ||
		project.ID != claim.Project || directory != claim.Directory || project.Worktree != claim.Directory {
		return false, ErrTaskAuthority
	}
	return true, nil
}

// ResolveNativeSteeringBinding retains an already selected native namespace,
// even when Git metadata later appears. Losing Git metadata cannot escape an
// earlier repository task's authority or unresolved native input.
func (s *Service) ResolveNativeSteeringBinding(node, owner, runtime, session, directory string, repository *Binding, allow bool) (*Binding, error) {
	native, err := NativeSteeringBinding(node, owner, runtime, session, directory)
	if err != nil {
		return nil, err
	}
	var result *Binding
	err = s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		managed, err := managedSteeringProject(tx, owner, runtime, session, directory, repository)
		if err != nil {
			return err
		}
		pin, exists, err := get[TaskAuthority](bucket(tx, "task_authorities"), taskScope(owner, native.ID))
		if err != nil {
			return err
		}
		if exists {
			if managed || pin.Node != node || pin.Owner != owner || pin.Project != native.ID {
				return ErrTaskAuthority
			}
			result = native
			return nil
		}
		if repository != nil && repository.Source == "verified-git" && validBinding(repository) {
			result = repository
			return nil
		}
		if err = checkNativeNamespaceTasks(tx, node, owner, runtime, session, native.ID); err != nil {
			return err
		}
		if allow {
			pins := bucket(tx, "task_authorities")
			if pins.Stats().KeyN >= 1024 {
				return ErrTaskLimit
			}
			if err = put(pins, taskScope(owner, native.ID), TaskAuthority{Owner: owner, Project: native.ID, Node: node, Pinned: now}); err != nil {
				return err
			}
		}
		result = native
		return nil
	})
	return result, err
}

func checkNativeNamespaceTasks(tx *bolt.Tx, node, owner, runtime, session, project string) error {
	return bucket(tx, "tasks").ForEach(func(_, raw []byte) error {
		var task CoordinatorTask
		if err := json.Unmarshal(raw, &task); err != nil {
			return err
		}
		if task.Owner == owner && task.Spec.Original.Node == node && task.Spec.Runtime == runtime && task.Spec.NativeSession == session && task.Project != project {
			return ErrTaskConflict
		}
		return nil
	})
}

func checkNativeSteeringRegistration(tx *bolt.Tx, node, owner string, input NativeTaskInput) error {
	native, err := NativeSteeringBinding(node, owner, input.Runtime, input.NativeSession, input.Project.Worktree)
	if err != nil {
		return err
	}
	if input.Project.Source == "native-session" {
		return checkNativeNamespaceTasks(tx, node, owner, input.Runtime, input.NativeSession, native.ID)
	}
	_, exists, err := get[TaskAuthority](bucket(tx, "task_authorities"), taskScope(owner, native.ID))
	if err != nil {
		return err
	}
	if exists {
		return ErrTaskConflict
	}
	return nil
}
