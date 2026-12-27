use crate::router::McpProtocolRouter;
use std::io::{self, BufRead, BufReader, Write};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::thread::{self, JoinHandle};

pub struct LocalMcpServerHandle {
    running: Arc<AtomicBool>,
    endpoint: String,
    thread: Option<JoinHandle<()>>,
}

impl LocalMcpServerHandle {
    pub fn endpoint(&self) -> &str {
        &self.endpoint
    }

    pub fn stop(&mut self) {
        self.running.store(false, Ordering::SeqCst);
        // Poke the endpoint once to unblock accept loop cleanly
        let _ = send_single_request(&self.endpoint, "");
        if let Some(h) = self.thread.take() {
            let _ = h.join();
        }
    }
}

impl Drop for LocalMcpServerHandle {
    fn drop(&mut self) {
        self.stop();
    }
}

// MARK: - Windows Named Pipe Transport (Current-User-Only DACL + PIPE_REJECT_REMOTE_CLIENTS)

#[cfg(windows)]
mod platform {
    use super::*;
    use std::ffi::OsStr;
    use std::fs::OpenOptions;
    use std::os::windows::ffi::OsStrExt;
    use std::os::windows::io::FromRawHandle;
    use std::ptr;
    use windows_sys::Win32::Foundation::{
        CloseHandle, GetLastError, LocalFree, ERROR_PIPE_CONNECTED, HANDLE, INVALID_HANDLE_VALUE,
    };
    use windows_sys::Win32::Security::Authorization::{
        ConvertSecurityDescriptorToStringSecurityDescriptorW,
        ConvertSidToStringSidW, ConvertStringSecurityDescriptorToSecurityDescriptorW,
        GetNamedSecurityInfoW, SDDL_REVISION_1, SE_FILE_OBJECT,
    };
    use windows_sys::Win32::Security::{
        GetTokenInformation, TokenUser, DACL_SECURITY_INFORMATION, PSECURITY_DESCRIPTOR,
        SECURITY_ATTRIBUTES, TOKEN_QUERY, TOKEN_USER,
    };
    use windows_sys::Win32::Storage::FileSystem::{
        FILE_FLAG_FIRST_PIPE_INSTANCE, PIPE_ACCESS_DUPLEX,
    };
    use windows_sys::Win32::System::Pipes::{
        ConnectNamedPipe, CreateNamedPipeW, DisconnectNamedPipe, PIPE_READMODE_BYTE,
        PIPE_REJECT_REMOTE_CLIENTS, PIPE_TYPE_BYTE, PIPE_WAIT,
    };
    use windows_sys::Win32::System::Threading::{GetCurrentProcess, OpenProcessToken};

    fn to_wide_null(s: &str) -> Vec<u16> {
        OsStr::new(s).encode_wide().chain(std::iter::once(0)).collect()
    }

    pub fn current_user_sid_string() -> io::Result<String> {
        unsafe {
            let mut token: HANDLE = ptr::null_mut();
            if OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut token) == 0 {
                return Err(io::Error::last_os_error());
            }

            let mut needed: u32 = 0;
            GetTokenInformation(token, TokenUser, ptr::null_mut(), 0, &mut needed);
            if needed == 0 {
                CloseHandle(token);
                return Err(io::Error::last_os_error());
            }

            let mut buf = vec![0u8; needed as usize];
            let ok = GetTokenInformation(
                token,
                TokenUser,
                buf.as_mut_ptr() as *mut _,
                needed,
                &mut needed,
            );
            CloseHandle(token);
            if ok == 0 {
                return Err(io::Error::last_os_error());
            }

            let token_user = &*(buf.as_ptr() as *const TOKEN_USER);
            let mut sid_wstr: *mut u16 = ptr::null_mut();
            if ConvertSidToStringSidW(token_user.User.Sid, &mut sid_wstr) == 0 || sid_wstr.is_null()
            {
                return Err(io::Error::last_os_error());
            }

            let mut len = 0usize;
            while *sid_wstr.add(len) != 0 {
                len += 1;
            }
            let slice = std::slice::from_raw_parts(sid_wstr, len);
            let sid = String::from_utf16_lossy(slice);
            LocalFree(sid_wstr as *mut _);
            Ok(sid)
        }
    }

    /// Queries the live Windows Named Pipe kernel DACL SDDL string and verifies it ONLY grants
    /// access to the current user's SID (zero Everyone / Users / Network ACEs).
    pub fn verify_endpoint_acl_current_user_only(pipe_name: &str) -> io::Result<String> {
        let user_sid = current_user_sid_string()?;
        let wide_name = to_wide_null(pipe_name);
        unsafe {
            let mut sd: PSECURITY_DESCRIPTOR = ptr::null_mut();
            let err = GetNamedSecurityInfoW(
                wide_name.as_ptr(),
                SE_FILE_OBJECT,
                DACL_SECURITY_INFORMATION,
                ptr::null_mut(),
                ptr::null_mut(),
                ptr::null_mut(),
                ptr::null_mut(),
                &mut sd,
            );
            if err != 0 || sd.is_null() {
                return Err(io::Error::from_raw_os_error(err as i32));
            }
            let mut sddl_ptr: *mut u16 = ptr::null_mut();
            let ok = ConvertSecurityDescriptorToStringSecurityDescriptorW(
                sd,
                SDDL_REVISION_1,
                DACL_SECURITY_INFORMATION,
                &mut sddl_ptr,
                ptr::null_mut(),
            );
            LocalFree(sd as *mut _);
            if ok == 0 || sddl_ptr.is_null() {
                return Err(io::Error::last_os_error());
            }
            let mut len = 0usize;
            while *sddl_ptr.add(len) != 0 {
                len += 1;
            }
            let sddl = String::from_utf16_lossy(std::slice::from_raw_parts(sddl_ptr, len));
            LocalFree(sddl_ptr as *mut _);

            let matches_current_user = sddl.contains(&format!(";;;{})", user_sid))
                || (user_sid.ends_with("-500") && sddl.contains(";;;LA)"));
            let ace_count = sddl.matches("(A;").count();
            if !sddl.starts_with("D:P(")
                || ace_count != 1
                || !matches_current_user
                || sddl.contains(";WD)")
                || sddl.contains(";BU)")
                || sddl.contains(";AU)")
                || sddl.contains(";AN)")
                || sddl.contains(";BA)")
            {
                return Err(io::Error::new(
                    io::ErrorKind::PermissionDenied,
                    format!("Named Pipe DACL is not strictly current-user-only: {}", sddl),
                ));
            }
            Ok(sddl)
        }
    }

    fn create_secured_pipe(pipe_name: &str, first_instance: bool) -> io::Result<HANDLE> {
        let sid = current_user_sid_string()?;
        // Protected DACL granting Generic All ONLY to current user SID
        let sddl = format!("D:P(A;;GA;;;{})", sid);
        let wide_sddl = to_wide_null(&sddl);
        let wide_pipe = to_wide_null(pipe_name);

        unsafe {
            let mut sd: PSECURITY_DESCRIPTOR = ptr::null_mut();
            if ConvertStringSecurityDescriptorToSecurityDescriptorW(
                wide_sddl.as_ptr(),
                SDDL_REVISION_1,
                &mut sd,
                ptr::null_mut(),
            ) == 0
            {
                return Err(io::Error::last_os_error());
            }

            let sa = SECURITY_ATTRIBUTES {
                nLength: std::mem::size_of::<SECURITY_ATTRIBUTES>() as u32,
                lpSecurityDescriptor: sd,
                bInheritHandle: 0,
            };

            let mut open_mode = PIPE_ACCESS_DUPLEX;
            if first_instance {
                open_mode |= FILE_FLAG_FIRST_PIPE_INSTANCE;
            }
            let pipe_mode = PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT | PIPE_REJECT_REMOTE_CLIENTS;

            let handle = CreateNamedPipeW(
                wide_pipe.as_ptr(),
                open_mode,
                pipe_mode,
                4,
                65536,
                65536,
                0,
                &sa,
            );
            LocalFree(sd as *mut _);

            if handle == INVALID_HANDLE_VALUE {
                return Err(io::Error::last_os_error());
            }
            Ok(handle)
        }
    }

    pub fn start_server(
        pipe_name: String,
        router: Arc<McpProtocolRouter>,
    ) -> io::Result<LocalMcpServerHandle> {
        // Validate creation of the first secured pipe instance synchronously before returning
        let initial_handle = create_secured_pipe(&pipe_name, true)? as usize;
        let running = Arc::new(AtomicBool::new(true));
        let run_flag = running.clone();
        let endpoint = pipe_name.clone();

        let thread = thread::spawn(move || {
            let mut next_handle: Option<HANDLE> = Some(initial_handle as HANDLE);
            while run_flag.load(Ordering::SeqCst) {
                let handle = match next_handle.take() {
                    Some(h) => h,
                    None => match create_secured_pipe(&pipe_name, false) {
                        Ok(h) => h,
                        Err(_) => break,
                    },
                };

                let connected = unsafe {
                    ConnectNamedPipe(handle, ptr::null_mut()) != 0
                        || GetLastError() == ERROR_PIPE_CONNECTED
                };

                if !connected || !run_flag.load(Ordering::SeqCst) {
                    unsafe {
                        DisconnectNamedPipe(handle);
                        CloseHandle(handle);
                    }
                    continue;
                }

                // Pre-create the next listening pipe instance BEFORE serving/closing the
                // current client so NPFS never has a zero-instance gap between rapid requests.
                if run_flag.load(Ordering::SeqCst) {
                    next_handle = create_secured_pipe(&pipe_name, false).ok();
                }

                // Wrap handle in std::fs::File for safe buffered line I/O
                let file = unsafe { std::fs::File::from_raw_handle(handle as *mut _) };
                let mut reader = BufReader::new(&file);
                let mut writer = &file;
                let mut line = String::new();

                while run_flag.load(Ordering::SeqCst) {
                    line.clear();
                    match reader.read_line(&mut line) {
                        Ok(0) => break,
                        Ok(_) => {
                            if let Some(resp) = router.handle_line(&line) {
                                let _ = writer.write_all(resp.as_bytes());
                                let _ = writer.write_all(b"\n");
                                let _ = writer.flush();
                            }
                        }
                        Err(_) => break,
                    }
                }
                drop(file);
            }
            if let Some(h) = next_handle.take() {
                unsafe {
                    CloseHandle(h);
                }
            }
        });

        Ok(LocalMcpServerHandle {
            running,
            endpoint,
            thread: Some(thread),
        })
    }

    pub fn send_single_request(pipe_name: &str, json_line: &str) -> io::Result<Option<String>> {
        let mut last_err = None;
        let mut file_opt = None;
        for _ in 0..25 {
            match OpenOptions::new().read(true).write(true).open(pipe_name) {
                Ok(f) => {
                    file_opt = Some(f);
                    break;
                }
                Err(e) => {
                    let code = e.raw_os_error().unwrap_or(0);
                    // ERROR_PIPE_BUSY (231) or transient ERROR_FILE_NOT_FOUND (2) during handover
                    if code == 231 || code == 2 {
                        last_err = Some(e);
                        thread::sleep(std::time::Duration::from_millis(5));
                        continue;
                    }
                    return Err(e);
                }
            }
        }
        let mut file = match file_opt {
            Some(f) => f,
            None => return Err(last_err.unwrap_or_else(|| io::Error::new(io::ErrorKind::NotFound, "Named pipe unavailable"))),
        };
        if json_line.is_empty() {
            return Ok(None);
        }
        file.write_all(json_line.as_bytes())?;
        file.write_all(b"\n")?;
        file.flush()?;

        let mut reader = BufReader::new(file);
        let mut resp = String::new();
        let n = reader.read_line(&mut resp)?;
        if n == 0 {
            Ok(None)
        } else {
            Ok(Some(resp.trim_end_matches(&['\r', '\n'][..]).to_string()))
        }
    }
}

// MARK: - Non-Windows Fallback (Unix Domain Socket 0600 for local Mac/Linux CI tests)

#[cfg(not(windows))]
mod platform {
    use super::*;
    use std::fs;
    use std::os::unix::fs::PermissionsExt;
    use std::os::unix::net::{UnixListener, UnixStream};

    pub fn verify_endpoint_acl_current_user_only(socket_path: &str) -> io::Result<String> {
        let meta = fs::metadata(socket_path)?;
        let mode = meta.permissions().mode() & 0o777;
        if mode != 0o600 {
            return Err(io::Error::new(
                io::ErrorKind::PermissionDenied,
                format!("Socket permissions must be 0600, got {:o}", mode),
            ));
        }
        Ok(format!("unix-mode:{:o}", mode))
    }

    pub fn start_server(
        socket_path: String,
        router: Arc<McpProtocolRouter>,
    ) -> io::Result<LocalMcpServerHandle> {
        let _ = fs::remove_file(&socket_path);
        let listener = UnixListener::bind(&socket_path)?;
        fs::set_permissions(&socket_path, fs::Permissions::from_mode(0o600))?;
        let running = Arc::new(AtomicBool::new(true));
        let run_flag = running.clone();
        let endpoint = socket_path.clone();

        let thread = thread::spawn(move || {
            for stream in listener.incoming() {
                if !run_flag.load(Ordering::SeqCst) {
                    break;
                }
                let Ok(stream) = stream else { continue };
                let Ok(mut writer) = stream.try_clone() else { continue };
                let mut reader = BufReader::new(stream);
                let mut line = String::new();
                while run_flag.load(Ordering::SeqCst) {
                    line.clear();
                    match reader.read_line(&mut line) {
                        Ok(0) => break,
                        Ok(_) => {
                            if let Some(resp) = router.handle_line(&line) {
                                let _ = writer.write_all(resp.as_bytes());
                                let _ = writer.write_all(b"\n");
                                let _ = writer.flush();
                            }
                        }
                        Err(_) => break,
                    }
                }
            }
            let _ = fs::remove_file(&socket_path);
        });

        Ok(LocalMcpServerHandle {
            running,
            endpoint,
            thread: Some(thread),
        })
    }

    pub fn send_single_request(socket_path: &str, json_line: &str) -> io::Result<Option<String>> {
        let mut stream = UnixStream::connect(socket_path)?;
        if json_line.is_empty() {
            return Ok(None);
        }
        stream.write_all(json_line.as_bytes())?;
        stream.write_all(b"\n")?;
        stream.flush()?;
        let mut reader = BufReader::new(stream);
        let mut resp = String::new();
        let n = reader.read_line(&mut resp)?;
        if n == 0 {
            Ok(None)
        } else {
            Ok(Some(resp.trim_end_matches(&['\r', '\n'][..]).to_string()))
        }
    }
}

pub fn start_local_mcp_server(
    endpoint: String,
    router: Arc<McpProtocolRouter>,
) -> io::Result<LocalMcpServerHandle> {
    platform::start_server(endpoint, router)
}

pub fn send_single_request(endpoint: &str, json_line: &str) -> io::Result<Option<String>> {
    platform::send_single_request(endpoint, json_line)
}

pub fn verify_endpoint_acl_current_user_only(endpoint: &str) -> io::Result<String> {
    platform::verify_endpoint_acl_current_user_only(endpoint)
}
