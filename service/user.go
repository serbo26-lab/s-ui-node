package service

import (
	"encoding/json"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/util"
	"github.com/alireza0/s-ui/util/common"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type UserService struct {
}

func (s *UserService) GetFirstUser() (*model.User, error) {
	db := database.GetDB()

	user := &model.User{}
	err := db.Model(model.User{}).
		First(user).
		Error
	if err != nil {
		return nil, err
	}
	return user, nil
}

// PasswordStrengthWarning describes why a freshly set password is obviously
// weak, or returns "" for one that is not. It only advises: callers warn and
// carry on. It returns the text instead of logging it because the CLI, which
// sets passwords too, never initialises the logger.
func PasswordStrengthWarning(password string) string {
	if len(password) < 8 {
		return "password is shorter than 8 characters, consider using a stronger password"
	}
	var hasUpper, hasLower, hasDigit bool
	for _, c := range password {
		switch {
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	if !hasUpper || !hasLower || !hasDigit {
		return "password lacks complexity (recommend using uppercase, lowercase, and digits)"
	}
	return ""
}

func (s *UserService) UpdateFirstUser(username string, password string) error {
	if username == "" {
		return common.NewError("username can not be empty")
	} else if password == "" {
		return common.NewError("password can not be empty")
	}
	hashedPass, err := util.HashPassword(password)
	if err != nil {
		return err
	}
	db := database.GetDB()
	user := &model.User{}
	err = db.Model(model.User{}).First(user).Error
	if database.IsNotFound(err) {
		user.Username = username
		user.Password = hashedPass
		return db.Model(model.User{}).Create(user).Error
	} else if err != nil {
		return err
	}
	return replaceCredentials(user, username, hashedPass)
}

// Compare against the authenticated snapshot. A concurrent credential change
// must win over any stale form, even when both passwords happen to be equal.
// Suppress SQL logging for this statement, which can include a legacy password.
func replaceCredentials(user *model.User, username, hash string) error {
	db := database.GetDB().Session(&gorm.Session{Logger: gormlogger.Discard})
	result := db.Model(&model.User{}).
		Where("id = ? AND username = ? AND password = ?", user.Id, user.Username, user.Password).
		Where("NOT EXISTS (SELECT 1 FROM users WHERE username = ? AND id <> ?)", username, user.Id).
		Updates(map[string]interface{}{"username": username, "password": hash})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return common.NewError("credentials changed or username already in use")
	}
	return nil
}

// Login returns the exact credentials that passed verification. Refetching them
// to issue a cookie could authenticate a login that has since been revoked.
func (s *UserService) Login(username string, password string, remoteIP string) (*model.User, error) {
	if locked, remaining := LoginLockedOut(remoteIP); locked {
		logger.Warning("login refused, too many failures from ", remoteIP)
		return nil, common.NewErrorf("too many failed attempts, try again in %d minute(s)",
			int(remaining.Minutes())+1)
	}

	user := s.CheckUser(username, password, remoteIP)
	if user == nil {
		if NoteLoginFailure(remoteIP) {
			logger.Warning("login locked out for ", remoteIP, " after ", maxLoginFailures, " failed attempts")
		}
		// The message stays the same whether the user exists or not.
		return nil, common.NewError("wrong user or password! IP: ", remoteIP)
	}

	NoteLoginSuccess(remoteIP)
	return user, nil
}

func (s *UserService) CheckUser(username string, password string, remoteIP string) *model.User {
	db := database.GetDB()

	user := &model.User{}
	err := db.Model(model.User{}).
		Where("username = ?", username).
		First(user).
		Error
	if database.IsNotFound(err) {
		// Same work as a real check, so an unknown username cannot be told
		// apart from a known one by how long the answer takes.
		util.BurnPasswordCheck(password)
		return nil
	} else if err != nil {
		logger.Warning("check user err:", err, " IP: ", remoteIP)
		return nil
	}

	if !util.CheckPassword(password, user.Password) {
		return nil
	}

	if !util.IsHashedPassword(user.Password) {
		hashedPass, err := util.HashPassword(password)
		if err != nil || replaceCredentials(user, user.Username, hashedPass) != nil {
			logger.Warning("unable to upgrade stored password")
			return nil
		}
		user.Password = hashedPass
	}

	lastLoginTxt := time.Now().Format("2006-01-02 15:04:05") + " " + remoteIP
	err = db.Model(model.User{}).
		Where("id = ?", user.Id).
		Update("last_logins", &lastLoginTxt).Error
	if err != nil {
		logger.Warning("unable to log login data", err)
	}
	return user
}

func (s *UserService) GetUsers() (*[]model.User, error) {
	var users []model.User
	db := database.GetDB()
	err := db.Model(model.User{}).Select("id,username,last_logins").Scan(&users).Error
	if err != nil {
		return nil, err
	}
	return &users, nil
}

// ChangePass uses only the user authenticated by the cookie middleware.
// The caller cannot select an account by submitting a different id or name.
func (s *UserService) ChangePass(user *model.User, oldPass, newUser, newPass string) (*model.User, error) {
	if user == nil || user.Id == 0 {
		return nil, common.NewError("not logged in")
	}
	if newUser == "" {
		return nil, common.NewError("username can not be empty")
	}
	if newPass == "" {
		return nil, common.NewError("password can not be empty")
	}
	if !util.CheckPassword(oldPass, user.Password) {
		return nil, common.NewError("wrong password")
	}
	hashedPass, err := util.HashPassword(newPass)
	if err != nil {
		return nil, err
	}
	if warning := PasswordStrengthWarning(newPass); warning != "" {
		logger.Warning("Weak password for user '", user.Username, "': ", warning)
	}
	if err := replaceCredentials(user, newUser, hashedPass); err != nil {
		return nil, err
	}
	// Do not re-read: another web or CLI change may already have won.
	return &model.User{Id: user.Id, Username: newUser, Password: hashedPass}, nil
}

func (s *UserService) LoadTokens() ([]byte, error) {
	db := database.GetDB()
	var tokens []model.Tokens
	err := db.Model(model.Tokens{}).Preload("User").Where("expiry == 0 or expiry > ?", time.Now().Unix()).Find(&tokens).Error
	if err != nil {
		return nil, err
	}
	var result []map[string]interface{}
	for _, t := range tokens {
		result = append(result, map[string]interface{}{
			"token":    t.Token,
			"expiry":   t.Expiry,
			"username": t.User.Username,
		})
	}
	jsonResult, _ := json.MarshalIndent(result, "", "  ")
	return jsonResult, nil
}

func (s *UserService) GetUserTokens(username string) (*[]model.Tokens, error) {
	db := database.GetDB()
	var token []model.Tokens
	err := db.Model(model.Tokens{}).Select("id,desc,'****' as token,expiry,user_id").Where("user_id = (select id from users where username = ?)", username).Find(&token).Error
	if err != nil && !database.IsNotFound(err) {
		println(err.Error())
		return nil, err
	}
	return &token, nil
}

func (s *UserService) AddToken(username string, expiry int64, desc string) (string, error) {
	db := database.GetDB()
	var userId uint
	err := db.Model(model.User{}).Where("username = ?", username).Select("id").Scan(&userId).Error
	if err != nil {
		return "", err
	}
	if expiry > 0 {
		expiry = expiry*86400 + time.Now().Unix()
	}
	token := &model.Tokens{
		Token:  common.Random(32),
		Desc:   desc,
		Expiry: expiry,
		UserId: userId,
	}
	err = db.Create(token).Error
	if err != nil {
		return "", err
	}
	return token.Token, nil
}

// DeleteToken removes one of the caller's own API tokens. The owner check is
// the point: the id came from the form with no constraint, so any logged-in
// user could revoke any other user's tokens by counting upwards.
func (s *UserService) DeleteToken(loginUser string, id string) error {
	if loginUser == "" {
		return common.NewError("not logged in")
	}
	db := database.GetDB()
	res := db.Where("id = ? AND user_id = (select id from users where username = ?)", id, loginUser).
		Delete(&model.Tokens{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return common.NewError("no such token")
	}
	return nil
}
