package store

import (
	"database/sql"
	"errors"
	"strings"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// StoredPlan holds the database metadata of a workspace plan whose Markdown
// body lives under <workspace>/.tether/plans/<Filename>.
type StoredPlan struct {
	Workspace  string
	ID         string
	Filename   string
	Session    string
	CreateTime int64 // unix nanoseconds
}

func (s *Store) KnowledgeNotes(workspace string) ([]*nodev1.Note, error) {
	rows, err := s.db.Query(`SELECT data FROM knowledge_notes WHERE workspace = ?`, workspace)
	if err != nil {
		return nil, err
	}
	return collect(rows, func() *nodev1.Note { return new(nodev1.Note) })
}

func (s *Store) KnowledgeNote(workspace, id string) (*nodev1.Note, bool, error) {
	var data []byte
	err := s.db.QueryRow(`SELECT data FROM knowledge_notes WHERE workspace = ? AND id = ?`, workspace, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	note := new(nodev1.Note)
	return note, true, proto.Unmarshal(data, note)
}

func (s *Store) PutKnowledgeNote(workspace, id string, note *nodev1.Note) error {
	data, err := proto.Marshal(note)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO knowledge_notes (workspace, id, data) VALUES (?, ?, ?)
		ON CONFLICT (workspace, id) DO UPDATE SET data = excluded.data`, workspace, id, data)
	return err
}

func (s *Store) DeleteKnowledgeNote(workspace, id string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM knowledge_notes WHERE workspace = ? AND id = ?`, workspace, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) KnowledgeTodos(workspace string) ([]*nodev1.ProjectTodo, error) {
	rows, err := s.db.Query(`SELECT data FROM knowledge_todos WHERE workspace = ? ORDER BY ord ASC`, workspace)
	if err != nil {
		return nil, err
	}
	return collect(rows, func() *nodev1.ProjectTodo { return new(nodev1.ProjectTodo) })
}

func (s *Store) PutKnowledgeTodo(workspace, id string, todo *nodev1.ProjectTodo) error {
	data, err := proto.Marshal(todo)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO knowledge_todos (workspace, id, ord, data)
		VALUES (?1, ?2, (SELECT COALESCE(MAX(ord), -1) + 1 FROM knowledge_todos WHERE workspace = ?1), ?3)
		ON CONFLICT (workspace, id) DO UPDATE SET data = excluded.data`, workspace, id, data)
	return err
}

func (s *Store) UpdateKnowledgeTodos(workspace string, todos []*nodev1.ProjectTodo) error {
	if len(todos) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range todos {
		_, id, _ := strings.Cut(t.Name, "/todos/")
		data, err := proto.Marshal(t)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE knowledge_todos SET data = ? WHERE workspace = ? AND id = ?`, data, workspace, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteKnowledgeTodos(workspace string, ids []string, updated []*nodev1.ProjectTodo) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var removed int64
	for _, id := range ids {
		res, err := tx.Exec(`DELETE FROM knowledge_todos WHERE workspace = ? AND id = ?`, workspace, id)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		removed += n
	}
	for _, t := range updated {
		_, id, _ := strings.Cut(t.Name, "/todos/")
		data, err := proto.Marshal(t)
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`UPDATE knowledge_todos SET data = ? WHERE workspace = ? AND id = ?`, data, workspace, id); err != nil {
			return 0, err
		}
	}
	return removed, tx.Commit()
}

func (s *Store) ReorderKnowledgeTodos(workspace string, ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE knowledge_todos SET ord = ? WHERE workspace = ? AND id = ?`, i, workspace, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) KnowledgePlans(workspace string) ([]StoredPlan, error) {
	rows, err := s.db.Query(`SELECT workspace, id, filename, session, create_time FROM knowledge_plans WHERE workspace = ?`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredPlan
	for rows.Next() {
		var p StoredPlan
		if err := rows.Scan(&p.Workspace, &p.ID, &p.Filename, &p.Session, &p.CreateTime); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) KnowledgePlan(workspace, id string) (StoredPlan, bool, error) {
	var p StoredPlan
	err := s.db.QueryRow(`SELECT workspace, id, filename, session, create_time FROM knowledge_plans WHERE workspace = ? AND id = ?`, workspace, id).
		Scan(&p.Workspace, &p.ID, &p.Filename, &p.Session, &p.CreateTime)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredPlan{}, false, nil
	}
	return p, err == nil, err
}

func (s *Store) PutKnowledgePlan(p StoredPlan) error {
	_, err := s.db.Exec(`INSERT INTO knowledge_plans (workspace, id, filename, session, create_time) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (workspace, id) DO UPDATE SET filename = excluded.filename, session = excluded.session`,
		p.Workspace, p.ID, p.Filename, p.Session, p.CreateTime)
	return err
}

func (s *Store) SetKnowledgePlanSession(workspace, id, session string) (bool, error) {
	res, err := s.db.Exec(`UPDATE knowledge_plans SET session = ? WHERE workspace = ? AND id = ?`, session, workspace, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) DeleteKnowledgePlan(workspace, id string, notes []*nodev1.Note, todos []*nodev1.ProjectTodo) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM knowledge_plans WHERE workspace = ? AND id = ?`, workspace, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	for _, note := range notes {
		_, nid, _ := strings.Cut(note.Name, "/notes/")
		data, err := proto.Marshal(note)
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec(`UPDATE knowledge_notes SET data = ? WHERE workspace = ? AND id = ?`, data, workspace, nid); err != nil {
			return false, err
		}
	}
	for _, todo := range todos {
		_, tid, _ := strings.Cut(todo.Name, "/todos/")
		data, err := proto.Marshal(todo)
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec(`UPDATE knowledge_todos SET data = ? WHERE workspace = ? AND id = ?`, data, workspace, tid); err != nil {
			return false, err
		}
	}
	return n > 0, tx.Commit()
}
