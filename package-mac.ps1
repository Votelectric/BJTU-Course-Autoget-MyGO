$ErrorActionPreference='Stop'
Set-Location $PSScriptRoot
New-Item -ItemType Directory -Path dist -Force | Out-Null
$plist=@"
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>local.course.bjtu</string>
<key>CFBundleName</key><string>BJTU Course</string>
<key>CFBundleExecutable</key><string>BJTU-Course</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>1.0.0</string>
<key>CFBundleVersion</key><string>1</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
"@
foreach($arch in 'arm64','amd64'){
 $file="build/$arch/BJTU-Course"
 $bin=[IO.File]::ReadAllBytes((Resolve-Path $file).Path)
 if([BitConverter]::ToUInt32($bin,0) -ne 4277009103 -or $bin[4] -ne $(if($arch -eq 'arm64'){12}else{7})){throw 'Unexpected Mach-O header'}
 $dest=Join-Path $PSScriptRoot "dist/BJTU-Course-macOS-$arch.zip"
 $zip=[IO.Compression.ZipFile]::Open($dest,'Create')
 try{
 foreach($name in 'Info.plist','MacOS/BJTU-Course'){
 $entry=$zip.CreateEntry("BJTU Course.app/Contents/$name")
 $out=$entry.Open()
 try{
 if($name -eq 'Info.plist'){$out.Write([Text.Encoding]::UTF8.GetBytes($plist));$entry.ExternalAttributes=0x81A40000}
 else{$out.Write($bin);$entry.ExternalAttributes=0x81ED0000}
 }finally{$out.Dispose()}
 }
 }finally{$zip.Dispose()}
 # Mark the ZIP creator as Unix so extractors retain the executable bit.
 $data=[IO.File]::ReadAllBytes($dest)
 $i=[BitConverter]::ToUInt32($data,$data.Length-6)
 foreach($n in 1,2){
 if([BitConverter]::ToUInt32($data,$i) -ne 0x02014b50){throw 'Invalid directory'}
 $data[$i+5]=3
 $i+=46+[BitConverter]::ToUInt16($data,$i+28)+[BitConverter]::ToUInt16($data,$i+30)+[BitConverter]::ToUInt16($data,$i+32)
 }
 [IO.File]::WriteAllBytes($dest,$data)
 tar -tvf $dest
}
