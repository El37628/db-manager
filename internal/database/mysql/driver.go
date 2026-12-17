package mysql

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/policy"
	mysqldriver "github.com/go-sql-driver/mysql"
)

// OpenConfig defines safe, framework-independent parameters for opening a MySQL or MariaDB pool.
type OpenConfig struct {
	Host         string
	Port         int
	Username     string
	Password     string
	Database     string
	TLSMode      string
	SSLCAAbs     string
	NetPolicy    *policy.NetworkPolicy
	DialTimeout  time.Duration
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
}

// OpenDB constructs a bounded *sql.DB using mysql.NewConnector with strict policy dialing and TLS rules.
func OpenDB(cfg OpenConfig) (*sql.DB, error) {
	if cfg.NetPolicy == nil {
		return nil, errors.New("network policy is required before opening database pool")
	}
	dialTimeout := cfg.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = 5 * time.Second
	}
	readTimeout := cfg.ReadTimeout
	if readTimeout <= 0 {
		readTimeout = 10 * time.Second
	}
	writeTimeout := cfg.WriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = 10 * time.Second
	}

	drvCfg := mysqldriver.NewConfig()
	drvCfg.User = cfg.Username
	drvCfg.Passwd = cfg.Password
	drvCfg.Net = "tcp"
	drvCfg.Addr = net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	drvCfg.DBName = cfg.Database
	drvCfg.Timeout = dialTimeout
	drvCfg.ReadTimeout = readTimeout
	drvCfg.WriteTimeout = writeTimeout
	drvCfg.MultiStatements = false
	drvCfg.InterpolateParams = false
	drvCfg.ParseTime = false
	drvCfg.AllowAllFiles = false
	drvCfg.AllowOldPasswords = false
	drvCfg.CheckConnLiveness = true

	if err := configureTLS(drvCfg, cfg.Host, cfg.TLSMode, cfg.SSLCAAbs); err != nil {
		return nil, err
	}

	portStr := strconv.Itoa(cfg.Port)
	targetHost := cfg.Host
	targetPort := cfg.Port
	netPolicy := cfg.NetPolicy

	drvCfg.DialFunc = func(ctx context.Context, network, _ string) (net.Conn, error) {
		ips, err := netPolicy.ValidateAndResolve(ctx, targetHost, targetPort)
		if err != nil {
			return nil, err
		}
		dialer := &net.Dialer{Timeout: dialTimeout}
		var lastErr error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), portStr))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr == nil {
			lastErr = errors.New("no resolved addresses available")
		}
		return nil, lastErr
	}

	connector, err := mysqldriver.NewConnector(drvCfg)
	if err != nil {
		return nil, ClassifyError(err)
	}
	return sql.OpenDB(connector), nil
}

func configureTLS(drvCfg *mysqldriver.Config, host, mode, caAbsPath string) error {
	var rootPool *x509.CertPool
	if caAbsPath != "" {
		pemBytes, err := os.ReadFile(caAbsPath)
		if err != nil {
			return &database.DomainError{
				Code:    database.ErrConnectionUnavailable,
				Message: "failed to read configured TLS CA certificate",
				Cause:   err,
			}
		}
		rootPool = x509.NewCertPool()
		if !rootPool.AppendCertsFromPEM(pemBytes) {
			return &database.DomainError{
				Code:    database.ErrConnectionUnavailable,
				Message: "configured TLS CA file contains no valid PEM certificates",
			}
		}
	}

	switch mode {
	case "", "verify_full":
		drvCfg.TLS = &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: host,
			RootCAs:    rootPool,
		}
		drvCfg.AllowFallbackToPlaintext = false
	case "verify_ca":
		roots := rootPool
		if roots == nil {
			sysRoots, err := x509.SystemCertPool()
			if err != nil {
				return &database.DomainError{
					Code:    database.ErrConnectionUnavailable,
					Message: "system TLS trust store is unavailable",
					Cause:   err,
				}
			}
			roots = sysRoots
		}
		drvCfg.TLS = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // Custom VerifyPeerCertificate enforces CA chain verification without hostname check.
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return errors.New("server presented no TLS certificates")
				}
				certs := make([]*x509.Certificate, 0, len(rawCerts))
				for _, raw := range rawCerts {
					cert, err := x509.ParseCertificate(raw)
					if err != nil {
						return err
					}
					certs = append(certs, cert)
				}
				intermediates := x509.NewCertPool()
				for _, ic := range certs[1:] {
					intermediates.AddCert(ic)
				}
				_, err := certs[0].Verify(x509.VerifyOptions{
					Roots:         roots,
					Intermediates: intermediates,
					CurrentTime:   time.Now(),
				})
				return err
			},
		}
		drvCfg.AllowFallbackToPlaintext = false
	case "preferred":
		drvCfg.TLSConfig = "preferred"
		drvCfg.AllowFallbackToPlaintext = true
	default:
		return fmt.Errorf("unsupported tls mode %q", mode)
	}
	return nil
}

// ClassifyError maps low-level MySQL/network/TLS errors into typed DomainErrors without leaking credentials.
func ClassifyError(err error) *database.DomainError {
	if err == nil {
		return nil
	}
	if domErr, ok := database.AsDomainError(err); ok {
		return domErr
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &database.DomainError{
			Code:    database.ErrQueryTimeout,
			Message: "database operation timed out",
			Cause:   err,
		}
	}
	if errors.Is(err, policy.ErrNetworkBlocked) || errors.Is(err, policy.ErrPortNotAllowed) || errors.Is(err, policy.ErrInvalidHostOrPort) {
		return &database.DomainError{
			Code:    database.ErrPermissionDenied,
			Message: "target database address is blocked by outbound network policy",
			Cause:   err,
		}
	}

	var mysqlErr *mysqldriver.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1045, 1698:
			if strings.Contains(mysqlErr.Message, "using password: NO") {
				return &database.DomainError{
					Code:    database.ErrPermissionDenied,
					Message: fmt.Sprintf("database authentication failed: no password was sent for this connection identity (code %d)", mysqlErr.Number),
					Cause:   err,
				}
			}
			return &database.DomainError{
				Code:    database.ErrPermissionDenied,
				Message: fmt.Sprintf("database authentication failed: check the configured username, password, and allowed client host (code %d)", mysqlErr.Number),
				Cause:   err,
			}
		case 1044, 1142, 1143, 1227:
			return &database.DomainError{
				Code:    database.ErrPermissionDenied,
				Message: fmt.Sprintf("database account lacked required privileges for this operation (code %d)", mysqlErr.Number),
				Cause:   err,
			}
		case 1205, 1317, 3024, 1969:
			return &database.DomainError{
				Code:    database.ErrQueryTimeout,
				Message: fmt.Sprintf("database query timed out or was interrupted (code %d)", mysqlErr.Number),
				Cause:   err,
			}
		case 1049, 1146:
			return &database.DomainError{
				Code:    database.ErrConnectionUnavailable,
				Message: fmt.Sprintf("requested database schema or table is unavailable (code %d)", mysqlErr.Number),
				Cause:   err,
			}
		default:
			return &database.DomainError{
				Code:    database.ErrConnectionUnavailable,
				Message: fmt.Sprintf("database returned error code %d", mysqlErr.Number),
				Cause:   err,
			}
		}
	}

	var certErr x509.CertificateInvalidError
	var unknownAuth x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	if errors.As(err, &certErr) || errors.As(err, &unknownAuth) || errors.As(err, &hostnameErr) || strings.Contains(strings.ToLower(err.Error()), "tls:") {
		return &database.DomainError{
			Code:    database.ErrConnectionUnavailable,
			Message: "database TLS verification failed",
			Cause:   err,
		}
	}

	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return &database.DomainError{
				Code:    database.ErrQueryTimeout,
				Message: "connection to database timed out",
				Cause:   err,
			}
		}
		return &database.DomainError{
			Code:    database.ErrConnectionUnavailable,
			Message: "unable to reach target database endpoint",
			Cause:   err,
		}
	}

	return &database.DomainError{
		Code:    database.ErrConnectionUnavailable,
		Message: "database connection failed",
		Cause:   err,
	}
}
