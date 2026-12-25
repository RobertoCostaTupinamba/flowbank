// Package identity atende cadastro, entrada, sessões, senha e segundo fator.
package identity

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/appapi"
	"flowbank/core/internal/session"
)

// AppHandler tem as operações do cliente.
type AppHandler struct{ accounts }

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(pool *pgxpool.Pool) (AppHandler, error) {
	a, err := newAccounts(pool, "app")
	return AppHandler{a}, err
}

func (h AppHandler) RegisterUser(ctx context.Context, request appapi.RegisterUserRequestObject) (appapi.RegisterUserResponseObject, error) {
	me, err := h.register(ctx, *request.Body)
	if err != nil {
		return nil, err
	}
	return appapi.RegisterUser201JSONResponse{Body: me}, nil
}

func (h AppHandler) Login(ctx context.Context, request appapi.LoginRequestObject) (appapi.LoginResponseObject, error) {
	stage, err := h.login(ctx, request.Body.Email, request.Body.Password, request.Params.FlowbankAppBrowser)
	if err != nil {
		return nil, err
	}
	state := appapi.SessionState{Stage: appapi.Full}
	if stage != "full" {
		state.Stage = appapi.SecondFactor
	}
	return appapi.Login200JSONResponse{Body: state}, nil
}

func (h AppHandler) Logout(ctx context.Context, _ appapi.LogoutRequestObject) (appapi.LogoutResponseObject, error) {
	if err := h.logout(ctx); err != nil {
		return nil, err
	}
	return appapi.Logout204Response{}, nil
}

func (h AppHandler) LogoutOthers(ctx context.Context, _ appapi.LogoutOthersRequestObject) (appapi.LogoutOthersResponseObject, error) {
	if err := h.logoutOthers(ctx); err != nil {
		return nil, err
	}
	return appapi.LogoutOthers204Response{}, nil
}

func (h AppHandler) SubmitSecondFactor(ctx context.Context, request appapi.SubmitSecondFactorRequestObject) (appapi.SubmitSecondFactorResponseObject, error) {
	if err := h.submitSecondFactor(ctx, request.Body.Code); err != nil {
		return nil, err
	}
	return appapi.SubmitSecondFactor200JSONResponse{Body: appapi.SessionState{Stage: appapi.Full}}, nil
}

func (h AppHandler) StepUp(ctx context.Context, request appapi.StepUpRequestObject) (appapi.StepUpResponseObject, error) {
	if err := h.stepUp(ctx, request.Body.Code); err != nil {
		return nil, err
	}
	return appapi.StepUp200JSONResponse{Body: appapi.SessionState{Stage: appapi.Full}}, nil
}

func (h AppHandler) GetMe(ctx context.Context, _ appapi.GetMeRequestObject) (appapi.GetMeResponseObject, error) {
	s, _ := session.From(ctx)
	me, err := loadMe(ctx, h.pool, s.UserID)
	if err != nil {
		return nil, err
	}
	return appapi.GetMe200JSONResponse(me), nil
}

func (h AppHandler) ChangePassword(ctx context.Context, request appapi.ChangePasswordRequestObject) (appapi.ChangePasswordResponseObject, error) {
	if err := h.changePassword(ctx, request.Body.CurrentPassword, request.Body.NewPassword); err != nil {
		return nil, err
	}
	return appapi.ChangePassword204Response{}, nil
}

func (h AppHandler) StartSecondFactor(ctx context.Context, request appapi.StartSecondFactorRequestObject) (appapi.StartSecondFactorResponseObject, error) {
	setup, err := h.startSecondFactor(ctx, request.Body.Password, request.Body.Code)
	if err != nil {
		return nil, err
	}
	return appapi.StartSecondFactor200JSONResponse(setup), nil
}

func (h AppHandler) ConfirmSecondFactor(ctx context.Context, request appapi.ConfirmSecondFactorRequestObject) (appapi.ConfirmSecondFactorResponseObject, error) {
	codes, err := h.confirmSecondFactor(ctx, request.Body.Code)
	if err != nil {
		return nil, err
	}
	var answer appapi.ConfirmSecondFactor200JSONResponse
	answer.Body.RecoveryCodes = codes[:]
	return answer, nil
}

func (h AppHandler) RemoveSecondFactor(ctx context.Context, _ appapi.RemoveSecondFactorRequestObject) (appapi.RemoveSecondFactorResponseObject, error) {
	if err := h.removeSecondFactor(ctx); err != nil {
		return nil, err
	}
	return appapi.RemoveSecondFactor204Response{}, nil
}

// AdminHandler tem as operações do administrador.
type AdminHandler struct{ accounts }

// NewAdminHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAdminHandler(pool *pgxpool.Pool) (AdminHandler, error) {
	a, err := newAccounts(pool, "admin")
	return AdminHandler{a}, err
}

func (h AdminHandler) Login(ctx context.Context, request adminapi.LoginRequestObject) (adminapi.LoginResponseObject, error) {
	stage, err := h.login(ctx, request.Body.Email, request.Body.Password, request.Params.FlowbankAdminBrowser)
	if err != nil {
		return nil, err
	}
	state := adminapi.SessionState{Stage: adminapi.Full}
	if stage != "full" {
		state.Stage = adminapi.SecondFactor
	}
	return adminapi.Login200JSONResponse{Body: state}, nil
}

func (h AdminHandler) Logout(ctx context.Context, _ adminapi.LogoutRequestObject) (adminapi.LogoutResponseObject, error) {
	if err := h.logout(ctx); err != nil {
		return nil, err
	}
	return adminapi.Logout204Response{}, nil
}

func (h AdminHandler) SubmitSecondFactor(ctx context.Context, request adminapi.SubmitSecondFactorRequestObject) (adminapi.SubmitSecondFactorResponseObject, error) {
	if err := h.submitSecondFactor(ctx, request.Body.Code); err != nil {
		return nil, err
	}
	return adminapi.SubmitSecondFactor200JSONResponse{Body: adminapi.SessionState{Stage: adminapi.Full}}, nil
}

func (h AdminHandler) StepUp(ctx context.Context, request adminapi.StepUpRequestObject) (adminapi.StepUpResponseObject, error) {
	if err := h.stepUp(ctx, request.Body.Code); err != nil {
		return nil, err
	}
	return adminapi.StepUp200JSONResponse{Body: adminapi.SessionState{Stage: adminapi.Full}}, nil
}

func (h AdminHandler) GetMe(ctx context.Context, _ adminapi.GetMeRequestObject) (adminapi.GetMeResponseObject, error) {
	s, _ := session.From(ctx)
	me := adminapi.GetMe200JSONResponse{Id: s.UserID}
	if err := h.pool.QueryRow(ctx, "SELECT email, display_name FROM users WHERE id = $1", s.UserID).Scan(&me.Email, &me.DisplayName); err != nil {
		return nil, err
	}
	return me, nil
}

func (h AdminHandler) ChangePassword(ctx context.Context, request adminapi.ChangePasswordRequestObject) (adminapi.ChangePasswordResponseObject, error) {
	if err := h.changePassword(ctx, request.Body.CurrentPassword, request.Body.NewPassword); err != nil {
		return nil, err
	}
	return adminapi.ChangePassword204Response{}, nil
}
