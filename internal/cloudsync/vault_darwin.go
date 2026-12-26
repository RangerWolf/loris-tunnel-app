//go:build darwin && cgo

package cloudsync

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>
static CFMutableDictionaryRef vault_query(char *service, char *account) {
 CFMutableDictionaryRef query=CFDictionaryCreateMutable(
    NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks
  );
 CFStringRef svc=CFStringCreateWithCString(NULL,service,kCFStringEncodingUTF8);
 CFStringRef name=CFStringCreateWithCString(NULL,account,kCFStringEncodingUTF8);
 CFDictionarySetValue(query,kSecClass,kSecClassGenericPassword);
 CFDictionarySetValue(query,kSecAttrService,svc);
 CFDictionarySetValue(query,kSecAttrAccount,name);
 CFRelease(svc);
 CFRelease(name);
 return query;
}
static OSStatus vault_get(char *service, char *account, char **data, long *length) {
 CFMutableDictionaryRef query=vault_query(service,account);
 CFDictionarySetValue(query,kSecReturnData,kCFBooleanTrue);
 CFDictionarySetValue(query,kSecMatchLimit,kSecMatchLimitOne);
 CFTypeRef result=NULL;
 OSStatus status=SecItemCopyMatching(query,&result);
 CFRelease(query);
 if(status!=errSecSuccess)return status;
 *length=CFDataGetLength((CFDataRef)result);
 *data=malloc(*length);
 if(*length>0&&!*data){CFRelease(result);return errSecAllocate;}
 memcpy(*data,CFDataGetBytePtr((CFDataRef)result),*length);
 CFRelease(result);return status;
}
static OSStatus vault_set(char *service, char *label, char *account, char *token) {
 CFMutableDictionaryRef query=vault_query(service,account);
 CFDataRef data=CFDataCreate(NULL,(const UInt8*)token,strlen(token));
 CFStringRef lbl=CFStringCreateWithCString(NULL,label,kCFStringEncodingUTF8);
 CFMutableDictionaryRef update=CFDictionaryCreateMutable(
    NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks
  );
 CFDictionarySetValue(update,kSecValueData,data);
 CFDictionarySetValue(update,kSecAttrLabel,lbl);
 OSStatus status=SecItemUpdate(query,update);
 if(status==errSecItemNotFound){
   CFDictionarySetValue(query,kSecValueData,data);
   CFDictionarySetValue(query,kSecAttrLabel,lbl);
   status=SecItemAdd(query,NULL);
 }
 CFRelease(lbl);CFRelease(data);CFRelease(update);CFRelease(query);return status;
}
static OSStatus vault_delete(char *service, char *account) {
 CFMutableDictionaryRef query=vault_query(service,account);
 OSStatus status=SecItemDelete(query);CFRelease(query);
 return status==errSecItemNotFound?errSecSuccess:status;
}
*/
import "C"
import (
	"fmt"
	"path/filepath"
	"unsafe"
)

const (
	errSecItemNotFound          = -25300
	errSecUserCanceled          = -128
	errSecAuthFailed            = -25293
	errSecInteractionNotAllowed = -25308
)

func classifyDarwinKeychainError(op string, status int) error {
	switch status {
	case errSecUserCanceled, errSecAuthFailed, errSecInteractionNotAllowed:
		return fmt.Errorf("Keychain %s denied (%d): %w", op, status, ErrVaultDenied)
	default:
		return fmt.Errorf("Keychain %s failed (%d): %w", op, status, ErrVaultUnavailable)
	}
}

type darwinServiceStore struct{}

func (darwinServiceStore) GetInService(service, account string) (string, bool, error) {
	sv, a := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(sv))
	defer C.free(unsafe.Pointer(a))
	var n C.long
	var p *C.char
	s := int(C.vault_get(sv, a, &p, &n))
	if s == errSecItemNotFound {
		return "", false, nil
	}
	if s != 0 {
		return "", false, classifyDarwinKeychainError("read", s)
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoStringN(p, C.int(n)), true, nil
}

func (darwinServiceStore) SetInService(service, label, account, token string) error {
	sv, lb, a, t := C.CString(service), C.CString(label), C.CString(account), C.CString(token)
	defer C.free(unsafe.Pointer(sv))
	defer C.free(unsafe.Pointer(lb))
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(t))
	s := int(C.vault_set(sv, lb, a, t))
	if s != 0 {
		return classifyDarwinKeychainError("write", s)
	}
	return nil
}

func (darwinServiceStore) DeleteInService(service, account string) error {
	sv, a := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(sv))
	defer C.free(unsafe.Pointer(a))
	s := int(C.vault_delete(sv, a))
	if s != 0 {
		return classifyDarwinKeychainError("delete", s)
	}
	return nil
}

// NewSystemVault returns a macOS vault backed by a single Keychain master key
// under the product-level service name ("cc.lorisdev.tunnel.vault") and a local
// AES-256-GCM encrypted vault.enc file, with transparent on-demand migration
// from legacy "cc.lorisdev.tunnel.cloud-sync" items.
func NewSystemVault(anchorDir string) Vault {
	store := newMigratingKeyStore(darwinServiceStore{})
	if anchorDir == "" {
		return SystemVault{}
	}
	return newEncryptedVault(filepath.Join(anchorDir, vaultFileName), store)
}

func (SystemVault) Get(account string) (string, error) {
	store := newMigratingKeyStore(darwinServiceStore{})
	val, found, err := store.GetKey(account)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrVaultNotFound
	}
	return val, nil
}

func (SystemVault) Set(account, token string) error {
	store := newMigratingKeyStore(darwinServiceStore{})
	if err := store.SetKey(account, token); err != nil {
		return err
	}
	// Remove stale legacy entry so rotated secrets cannot resurrect.
	_ = store.DeleteLegacyKey(account)
	return nil
}

func (SystemVault) Delete(account string) error {
	store := newMigratingKeyStore(darwinServiceStore{})
	return store.DeleteKey(account)
}
