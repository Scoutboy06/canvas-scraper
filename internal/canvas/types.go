package canvas

type Course struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	CourseCode string `json:"course_code"`
}

type Module struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
}

type ModuleItem struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	ContentID   *int64 `json:"content_id"`
	PageURL     string `json:"page_url"`
	ExternalURL string `json:"external_url"`
	Position    int    `json:"position"`
}

type File struct {
	ID               int64  `json:"id"`
	DisplayName      string `json:"display_name"`
	Filename         string `json:"filename"`
	URL              string `json:"url"`
	Size             int64  `json:"size"`
	UpdatedAt        string `json:"updated_at"`
	ContentTypeDash  string `json:"content-type"`
	ContentTypeSnake string `json:"content_type"`
}

func (f File) Name() string {
	if f.DisplayName != "" {
		return f.DisplayName
	}
	return f.Filename
}

func (f File) ContentType() string {
	if f.ContentTypeSnake != "" {
		return f.ContentTypeSnake
	}
	return f.ContentTypeDash
}

type Page struct {
	PageID    int64   `json:"page_id"`
	URL       string  `json:"url"`
	Title     string  `json:"title"`
	Body      *string `json:"body"`
	UpdatedAt string  `json:"updated_at"`
}

type Assignment struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	UpdatedAt   string  `json:"updated_at"`
}
