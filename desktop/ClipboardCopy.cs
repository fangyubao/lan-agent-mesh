using System;
using System.Runtime.InteropServices;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using Forms = System.Windows.Forms;

partial class Desk {
 // Keep all clipboard operations on the WPF STA. Use one OLE attempt per
 // dispatcher turn so a busy clipboard does not stall the main window.
 int copySequence;
 static readonly int[] copyDelays={0,30,60,100,150,200,250,300,400};

 static Task<bool> WriteClipboard(string text,Func<bool> current){
  if(String.IsNullOrEmpty(text))return Task.FromResult(false);
  var data=new Forms.DataObject();
  data.SetText(text,Forms.TextDataFormat.UnicodeText);
  return RetryCopy(()=>Forms.Clipboard.SetDataObject(data,true,0,0),current);
 }
 static async Task<bool> RetryCopy(Action write,Func<bool> current){
  foreach(int delay in copyDelays){
   if(delay>0)await Task.Delay(delay);
   if(!current())return false;
   try{
    write();
    return true;
   }catch(ExternalException){
    // Another application can hold the clipboard even during the final flush.
   }
  }
  return false;
 }

 // Only the most recent copy may retry. Never apply a delayed write after
 // switching to a modal dialog or closing the window that supplied the text.
 async Task<bool?> CopyText(Window owner,string text){
  int id=++copySequence;
  Func<bool> current=()=>id==copySequence&&owner.IsVisible&&owner.IsEnabled&&!exiting;
  bool copied=await WriteClipboard(text,current);
  if(!current())return null;
  return copied;
 }
 const string copyHelp="剪贴板暂时不可用。内容已保留，请稍后重试或按 Ctrl+C。";
 static void SelectForCopy(TextBox field,TextBlock status){
  status.Text=copyHelp;status.Foreground=C(muted);
  field.Focus();field.SelectAll();
 }

 void CopyControls(Window window,StackPanel panel,TextBox field,TextBlock status,
                   string label,string success,bool autoCopy,bool closeOnSuccess){
  var button=Btn(label,()=>{},true);
  panel.Children.Add(Pad(button,0,12,0,0));
  Func<string,Task> write=async value=>{
   if(!button.IsEnabled||String.IsNullOrEmpty(value))return;
   button.IsEnabled=false;
   status.Text="正在复制…";status.Foreground=C(muted);
   try{
    var result=await CopyText(window,value);
    if(!result.HasValue)return;
    if(!result.Value){
     SelectForCopy(field,status);
     button.Content="重试复制";
     return;
    }
    button.Content=label;
    status.Text=value==field.Text?success:"已复制选中的文字。";status.Foreground=C(green);
    if(closeOnSuccess&&value==field.Text)window.Close();
   }finally{button.IsEnabled=true;}
  };
  button.Click+=async (s,e)=>await write(field.Text);
  field.CommandBindings.Add(new CommandBinding(ApplicationCommands.Copy,
   async (s,e)=>{e.Handled=true;await write(field.SelectedText);},
   (s,e)=>{e.CanExecute=field.SelectionLength>0&&button.IsEnabled;e.Handled=true;}));
  window.Loaded+=async (s,e)=>{
   if(autoCopy)await write(field.Text);
   else if(status.Text==copyHelp)SelectForCopy(field,status);
  };
 }

 async void CopyAddress(string label,string value){
  stamp.Text="正在复制"+label+"…";
  var result=await CopyText(this,value);
  if(!result.HasValue)return;
  if(result.Value){stamp.Text="已复制"+label;return;}
  stamp.Text="请手动复制"+label;
  StackPanel panel;
  var window=Modal("复制"+label,copyHelp,out panel);
  var text=Input(value,true);text.IsReadOnly=true;
  panel.Children.Add(text);
  CopyControls(window,panel,text,(TextBlock)panel.Children[1],"重试复制","已复制"+label,false,true);
  window.ShowDialog();
 }
}
