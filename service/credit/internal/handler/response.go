package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/service/credit/internal/credit"
)

func writeOK(w http.ResponseWriter, data any) {
	response.WriteOK(w, data)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var insufficient *credit.InsufficientCreditError
	if errors.As(err, &insufficient) {
		appErr := apperror.InsufficientCredit(insufficient.Error())
		status, payload := response.GoZeroErrorHandlerCtx(r.Context(), appErr)
		writePayload(w, status, payload)
		return
	}
	if errors.Is(err, credit.ErrInconsistentAccount) {
		err = apperror.Internal("credit state is inconsistent")
	}
	status, payload := response.GoZeroErrorHandlerCtx(r.Context(), err)
	writePayload(w, status, payload)
}

func writePayload(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
